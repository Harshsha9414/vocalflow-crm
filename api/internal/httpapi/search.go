package httpapi

import (
	"net/http"
	"strings"
)

type searchCustomer struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Phone        string `json:"phone,omitempty"`
	BalancePaise int64  `json:"balance_paise"`
}

type searchItem struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Unit      string  `json:"unit"`
	QtyOnHand float64 `json:"qty_on_hand"`
	Low       bool    `json:"low"`
}

type searchInvoice struct {
	ID           string `json:"id"`
	Number       string `json:"number"`
	CustomerName string `json:"customer_name"`
	TotalPaise   int64  `json:"total_paise"`
	Status       string `json:"status"`
}

func (h *Handlers) search(w http.ResponseWriter, r *http.Request) {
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
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	if len([]rune(q)) < 2 {
		writeJSON(w, http.StatusOK, map[string]any{"customers": []any{}, "items": []any{}, "invoices": []any{}})
		return
	}

	customers, _ := h.repo.ListCustomers(r.Context(), *user.BusinessID, 500)
	items, _ := h.repo.ListItems(r.Context(), *user.BusinessID, 500)
	invoices, _ := h.repo.ListInvoices(r.Context(), *user.BusinessID, 500)

	outCustomers := make([]searchCustomer, 0, 5)
	for _, customer := range customers {
		if len(outCustomers) >= 5 {
			break
		}
		phone := ""
		if customer.Phone != nil {
			phone = *customer.Phone
		}
		if strings.Contains(strings.ToLower(customer.Name), q) || strings.Contains(phone, q) {
			outCustomers = append(outCustomers, searchCustomer{
				ID: customer.ID.Hex(), Name: customer.Name, Phone: phone, BalancePaise: customer.BalancePaise,
			})
		}
	}

	outItems := make([]searchItem, 0, 5)
	for _, item := range items {
		if len(outItems) >= 5 {
			break
		}
		if strings.Contains(strings.ToLower(item.Name), q) {
			outItems = append(outItems, searchItem{
				ID: item.ID.Hex(), Name: item.Name, Unit: item.Unit,
				QtyOnHand: item.QtyOnHand, Low: item.QtyOnHand <= item.LowStockThreshold,
			})
		}
	}

	outInvoices := make([]searchInvoice, 0, 5)
	for _, invoice := range invoices {
		if len(outInvoices) >= 5 {
			break
		}
		if strings.Contains(strings.ToLower(invoice.Number), q) ||
			strings.Contains(strings.ToLower(invoice.CustomerSnapshot.Name), q) {
			outInvoices = append(outInvoices, searchInvoice{
				ID: invoice.ID.Hex(), Number: invoice.Number,
				CustomerName: invoice.CustomerSnapshot.Name, TotalPaise: invoice.TotalPaise, Status: invoice.Status,
			})
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"customers": outCustomers,
		"items":     outItems,
		"invoices":  outInvoices,
	})
}
