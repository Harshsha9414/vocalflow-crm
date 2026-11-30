package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"go.mongodb.org/mongo-driver/bson/primitive"

	"vocalflow/api/internal/repo"
)

type paymentAllocationDTO struct {
	InvoiceID   string `json:"invoice_id"`
	AmountPaise int64  `json:"amount_paise"`
}

type paymentDTO struct {
	ID               string                 `json:"id"`
	CustomerID       string                 `json:"customer_id"`
	CustomerName     string                 `json:"customer_name"`
	AmountPaise      int64                  `json:"amount_paise"`
	Mode             string                 `json:"mode"`
	Reference        string                 `json:"reference,omitempty"`
	UnallocatedPaise int64                  `json:"unallocated_paise"`
	Allocations      []paymentAllocationDTO `json:"allocations"`
	AllocationCount  int                    `json:"allocation_count"`
	ReceivedAt       string                 `json:"received_at"`
}

func (h *Handlers) listPayments(w http.ResponseWriter, r *http.Request) {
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
	limit := int64(100)
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			limit = n
		}
	}
	payments, err := h.repo.ListPayments(r.Context(), *user.BusinessID, limit)
	if err != nil {
		h.log.Error("list payments", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not load payments.", nil)
		return
	}
	customers, _ := h.repo.ListCustomers(r.Context(), *user.BusinessID, 500)
	names := make(map[primitive.ObjectID]string, len(customers))
	for _, c := range customers {
		names[c.ID] = c.Name
	}
	out := make([]paymentDTO, 0, len(payments))
	for _, p := range payments {
		name := names[p.CustomerID]
		if name == "" {
			name = "Cash Customer"
		}
		allocations := make([]paymentAllocationDTO, 0, len(p.Allocations))
		for _, allocation := range p.Allocations {
			allocations = append(allocations, paymentAllocationDTO{
				InvoiceID: allocation.InvoiceID.Hex(), AmountPaise: allocation.AmountPaise,
			})
		}
		out = append(out, paymentDTO{
			ID:               p.ID.Hex(),
			CustomerID:       p.CustomerID.Hex(),
			CustomerName:     name,
			AmountPaise:      p.AmountPaise,
			Mode:             p.Mode,
			Reference:        p.Reference,
			UnallocatedPaise: p.UnallocatedPaise,
			Allocations:      allocations,
			AllocationCount:  len(p.Allocations),
			ReceivedAt:       p.ReceivedAt.UTC().Format(time.RFC3339),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"payments": out})
}

func (h *Handlers) voidPayment(w http.ResponseWriter, r *http.Request) {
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
	id, ok := objectIDParam(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "BAD_ID", "Payment id is not valid.", nil)
		return
	}
	pay, err := h.repo.VoidPayment(r.Context(), *user.BusinessID, id, user.ID)
	if err != nil {
		switch {
		case errors.Is(err, repo.ErrPaymentVoided):
			writeError(w, http.StatusConflict, "ALREADY_VOID", "That payment is already void.", nil)
		case errors.Is(err, repo.ErrNotFound):
			writeError(w, http.StatusNotFound, "NOT_FOUND", "Payment not found.", nil)
		default:
			h.log.Error("void payment", "err", err)
			writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not void the payment.", nil)
		}
		return
	}
	writeJSON(w, http.StatusOK, pay)
}
