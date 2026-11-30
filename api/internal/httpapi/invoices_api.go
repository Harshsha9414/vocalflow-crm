package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/skip2/go-qrcode"
	"go.mongodb.org/mongo-driver/bson/primitive"

	"vocalflow/api/internal/repo"
)

func (h *Handlers) listInvoices(w http.ResponseWriter, r *http.Request) {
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

	items, err := h.repo.ListInvoices(r.Context(), *user.BusinessID, 50)
	if err != nil {
		h.log.Error("list invoices", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not load invoices.", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"invoices": items})
}

func (h *Handlers) getInvoice(w http.ResponseWriter, r *http.Request) {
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
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Invoice not found.", nil)
		return
	}

	inv, err := h.repo.InvoiceByID(r.Context(), *user.BusinessID, id)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "Invoice not found.", nil)
			return
		}
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not load the invoice.", nil)
		return
	}
	writeJSON(w, http.StatusOK, inv)
}

type voidRequest struct {
	Reason string `json:"reason"`
}

func (h *Handlers) voidInvoice(w http.ResponseWriter, r *http.Request) {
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
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Invoice not found.", nil)
		return
	}

	var req voidRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = "cancelled"
	}

	inv, err := h.repo.VoidInvoice(r.Context(), *user.BusinessID, id, reason, user.ID)
	if err != nil {
		switch {
		case errors.Is(err, repo.ErrInvoiceNotVoidable):
			writeError(w, http.StatusConflict, "NOT_VOIDABLE", "Only unpaid invoices can be voided.", nil)
		case errors.Is(err, repo.ErrNotFound):
			writeError(w, http.StatusNotFound, "NOT_FOUND", "Invoice not found.", nil)
		default:
			h.log.Error("void invoice", "err", err)
			writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not void the invoice.", nil)
		}
		return
	}
	writeJSON(w, http.StatusOK, inv)
}

func (h *Handlers) invoiceQR(w http.ResponseWriter, r *http.Request) {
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
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Invoice not found.", nil)
		return
	}

	inv, err := h.repo.InvoiceByID(r.Context(), *user.BusinessID, id)
	if err != nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Invoice not found.", nil)
		return
	}

	business, err := h.repo.BusinessByID(r.Context(), *user.BusinessID)
	if err != nil || business.UPIID == "" {
		writeError(w, http.StatusNotFound, "UPI_NOT_SET", "No UPI ID is set for this business.", nil)
		return
	}

	q := url.Values{}
	q.Set("pa", business.UPIID)
	q.Set("pn", business.Name)
	q.Set("am", fmt.Sprintf("%.2f", float64(inv.TotalPaise)/100))
	q.Set("cu", "INR")
	q.Set("tn", inv.Number)
	uri := "upi://pay?" + q.Encode()

	png, err := qrcode.Encode(uri, qrcode.Medium, 420)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "QR_FAILED", "Could not build the QR code.", nil)
		return
	}

	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(png)
}
