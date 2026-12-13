package httpapi

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson/primitive"

	"vocalflow/api/internal/models"
	"vocalflow/api/internal/repo"
)

var nonDigits = regexp.MustCompile(`\D`)

var (
	errCustomerNeedsField = errors.New("customer needs a name or a phone")
	errInvalidPhone       = errors.New("that phone number doesn't look right")
	errCustomerExists     = errors.New("a customer with that phone already exists")
)

func normalizePhone(raw string) (string, error) {
	digits := nonDigits.ReplaceAllString(raw, "")
	if digits == "" {
		return "", nil
	}
	if len(digits) == 12 && strings.HasPrefix(digits, "91") {
		digits = digits[2:]
	}
	if len(digits) != 10 || digits[0] < '6' || digits[0] > '9' {
		return "", errInvalidPhone
	}
	return digits, nil
}

// commitCustomer is the single write path for a customer, used by both voice
// confirmation and the typed form. It never trusts a proposal it has not
// re-validated.
type customerDraft struct {
	Name    string
	Phone   string
	Address string
}

func (h *Handlers) commitCustomer(ctx context.Context, businessID, userID primitive.ObjectID, draft customerDraft, via string, openingPaise int64) (*models.Customer, error) {
	name := strings.TrimSpace(draft.Name)
	phone, err := normalizePhone(draft.Phone)
	if err != nil {
		return nil, err
	}
	if name == "" && phone == "" {
		return nil, errCustomerNeedsField
	}

	if phone != "" {
		existing, err := h.repo.CustomerByPhone(ctx, businessID, phone)
		if err == nil && existing != nil {
			return nil, errCustomerExists
		}
		if err != nil && !errors.Is(err, repo.ErrNotFound) {
			return nil, err
		}
	}

	now := time.Now().UTC()
	c := &models.Customer{
		ID:           primitive.NewObjectID(),
		BusinessID:   businessID,
		Name:         name,
		IsWalkin:     false,
		BalancePaise: 0,
		CreatedVia:   via,
		CreatedBy:    userID,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if c.Name == "" {
		c.Name = "Customer"
	}
	c.NameNormalized = normalize(c.Name)
	if phone != "" {
		c.Phone = &phone
	}
	if strings.TrimSpace(draft.Address) != "" {
		c.Address = models.Address{Line1: strings.TrimSpace(draft.Address)}
	}

	if openingPaise > 0 {
		if err := h.repo.CreateCustomerWithOpening(ctx, c, openingPaise); err != nil {
			if errors.Is(err, repo.ErrPhoneTaken) {
				return nil, errCustomerExists
			}
			return nil, err
		}
		return c, nil
	}

	if err := h.repo.CreateCustomer(ctx, c); err != nil {
		if errors.Is(err, repo.ErrPhoneTaken) {
			return nil, errCustomerExists
		}
		return nil, err
	}
	return c, nil
}

type customerRequest struct {
	Name                string `json:"name"`
	Phone               string `json:"phone"`
	Address             string `json:"address"`
	OpeningBalancePaise int64  `json:"opening_balance_paise"`
}

func (h *Handlers) listCustomers(w http.ResponseWriter, r *http.Request) {
	uid, ok := userIDFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "Sign in to continue.", nil)
		return
	}
	user, err := h.repo.UserByID(r.Context(), uid)
	if err != nil || user.BusinessID == nil {
		writeError(w, http.StatusConflict, "ONBOARDING_REQUIRED", "Finish onboarding first.", nil)
		return
	}

	limit := int64(50)
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			limit = n
		}
	}

	items, err := h.repo.ListCustomers(r.Context(), *user.BusinessID, limit)
	if err != nil {
		h.log.Error("list customers", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not load customers.", nil)
		return
	}
	invoices, err := h.repo.ListInvoices(r.Context(), *user.BusinessID, 1000)
	if err == nil {
		type stats struct {
			sales int64
			bills int
			open  int
			last  time.Time
		}
		byCustomer := make(map[primitive.ObjectID]*stats, len(items))
		for _, invoice := range invoices {
			if invoice.Status == "void" {
				continue
			}
			entry := byCustomer[invoice.CustomerID]
			if entry == nil {
				entry = &stats{}
				byCustomer[invoice.CustomerID] = entry
			}
			entry.sales += invoice.TotalPaise
			entry.bills++
			if max64(0, invoice.ReceivablePaise-invoice.PaidPaise) > 0 {
				entry.open++
			}
			if invoice.IssuedAt.After(entry.last) {
				entry.last = invoice.IssuedAt
			}
		}
		for i := range items {
			if entry, ok := byCustomer[items[i].ID]; ok {
				items[i].LifetimeSalesPaise = entry.sales
				items[i].OpenBills = entry.open
				if entry.bills > 0 {
					items[i].AverageBillPaise = entry.sales / int64(entry.bills)
				}
				if !entry.last.IsZero() {
					last := entry.last
					items[i].LastPurchaseAt = &last
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"customers": items})
}

func (h *Handlers) createCustomer(w http.ResponseWriter, r *http.Request) {
	uid, ok := userIDFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "Sign in to continue.", nil)
		return
	}
	var req customerRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	user, err := h.repo.UserByID(r.Context(), uid)
	if err != nil || user.BusinessID == nil {
		writeError(w, http.StatusConflict, "ONBOARDING_REQUIRED", "Finish onboarding first.", nil)
		return
	}

	c, err := h.commitCustomer(r.Context(), *user.BusinessID, uid, customerDraft{
		Name: req.Name, Phone: req.Phone, Address: req.Address,
	}, "typed", req.OpeningBalancePaise)
	if err != nil {
		switch {
		case errors.Is(err, errInvalidPhone), errors.Is(err, errCustomerNeedsField):
			writeError(w, http.StatusUnprocessableEntity, "VALIDATION_FAILED", err.Error(), nil)
		case errors.Is(err, errCustomerExists):
			writeError(w, http.StatusConflict, "DUPLICATE", err.Error(), nil)
		default:
			h.log.Error("create customer", "err", err)
			writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not save the customer.", nil)
		}
		return
	}
	writeJSON(w, http.StatusCreated, c)
}

func (h *Handlers) getCustomer(w http.ResponseWriter, r *http.Request) {
	uid, ok := userIDFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "Sign in to continue.", nil)
		return
	}
	user, err := h.repo.UserByID(r.Context(), uid)
	if err != nil || user.BusinessID == nil {
		writeError(w, http.StatusConflict, "ONBOARDING_REQUIRED", "Finish onboarding first.", nil)
		return
	}
	id, err := primitive.ObjectIDFromHex(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Customer not found.", nil)
		return
	}
	c, err := h.repo.CustomerByID(r.Context(), *user.BusinessID, id)
	if err != nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Customer not found.", nil)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (h *Handlers) customerStatement(w http.ResponseWriter, r *http.Request) {
	uid, ok := userIDFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "Sign in to continue.", nil)
		return
	}
	user, err := h.repo.UserByID(r.Context(), uid)
	if err != nil || user.BusinessID == nil {
		writeError(w, http.StatusConflict, "ONBOARDING_REQUIRED", "Finish onboarding first.", nil)
		return
	}
	id, err := primitive.ObjectIDFromHex(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Customer not found.", nil)
		return
	}

	c, err := h.repo.CustomerByID(r.Context(), *user.BusinessID, id)
	if err != nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Customer not found.", nil)
		return
	}
	entries, err := h.repo.Statement(r.Context(), *user.BusinessID, id)
	if err != nil {
		h.log.Error("statement", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not load the ledger.", nil)
		return
	}
	invoices, err := h.repo.OutstandingInvoices(r.Context(), *user.BusinessID, id)
	if err != nil {
		h.log.Error("outstanding", "err", err)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"customer":      c,
		"entries":       entries,
		"invoices":      invoices,
		"balance_paise": c.BalancePaise,
	})
}

func (h *Handlers) deleteCustomer(w http.ResponseWriter, r *http.Request) {
	uid, ok := userIDFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "Sign in to continue.", nil)
		return
	}
	user, err := h.repo.UserByID(r.Context(), uid)
	if err != nil || user.BusinessID == nil {
		writeError(w, http.StatusConflict, "ONBOARDING_REQUIRED", "Finish onboarding first.", nil)
		return
	}
	customerID, ok := objectIDParam(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "BAD_ID", "Customer id is not valid.", nil)
		return
	}
	invoices, payments, ledger, err := h.repo.CustomerHistory(r.Context(), *user.BusinessID, customerID)
	if err != nil {
		h.log.Error("customer history", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not check the customer.", nil)
		return
	}
	if invoices+payments+ledger > 0 {
		writeError(w, http.StatusConflict, "CUSTOMER_HAS_HISTORY",
			"This customer has bills or payments. Void them first — history is never deleted.", nil)
		return
	}
	if err := h.repo.DeleteCustomer(r.Context(), *user.BusinessID, customerID, uid); err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "Customer not found.", nil)
			return
		}
		if errors.Is(err, repo.ErrCustomerHasHistory) {
			writeError(w, http.StatusConflict, "CUSTOMER_HAS_HISTORY",
				"This customer has bills or payments. Void them first — history is never deleted.", nil)
			return
		}
		h.log.Error("delete customer", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not delete the customer.", nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
