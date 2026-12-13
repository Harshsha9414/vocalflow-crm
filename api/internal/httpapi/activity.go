package httpapi

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

type revertInfo struct {
	Enabled bool   `json:"enabled"`
	Reason  string `json:"reason,omitempty"`
}

type activityEvent struct {
	ID          string      `json:"id"`
	Type        string      `json:"type"`
	Title       string      `json:"title"`
	Detail      string      `json:"detail"`
	Date        time.Time   `json:"date"`
	Href        string      `json:"href"`
	AmountPaise int64       `json:"amount_paise,omitempty"`
	Tone        string      `json:"tone"`
	Revert      *revertInfo `json:"revert,omitempty"`
}

func (h *Handlers) activity(w http.ResponseWriter, r *http.Request) {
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
	limit := 100
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 300 {
			limit = n
		}
	}
	filter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("type")))

	invoices, _ := h.repo.ListInvoices(r.Context(), *user.BusinessID, 1000)
	payments, _ := h.repo.ListPayments(r.Context(), *user.BusinessID, 500)
	customers, _ := h.repo.ListCustomers(r.Context(), *user.BusinessID, 1000)
	items, _ := h.repo.ListItems(r.Context(), *user.BusinessID, 1000)
	notes, _ := h.repo.ListAllNotes(r.Context(), *user.BusinessID, 300)

	names := make(map[string]string, len(customers))
	for _, c := range customers {
		names[c.ID.Hex()] = c.Name
	}

	// Revert hints must mirror the delete/void guards exactly: a customer with
	// any invoice, payment or ledger entry (dues or opening balance) cannot be
	// deleted, and a bill with any payment cannot be voided.
	history, historyErr := h.repo.CustomerIDsHavingHistory(r.Context(), *user.BusinessID)
	if historyErr != nil {
		h.log.Error("activity customer history", "err", historyErr)
		// The hint check failed: degrade to the conservative blocked state.
		history = map[primitive.ObjectID]bool{}
		for _, c := range customers {
			history[c.ID] = true
		}
	}
	blockedCustomerRevert := &revertInfo{Enabled: false, Reason: "This customer has bills, payments or dues — history is never deleted."}

	// Items follow the DeleteItem guard: sold or reverted stock blocks removal.
	itemHistory, itemHistoryErr := h.repo.ItemIDsHavingHistory(r.Context(), *user.BusinessID)
	if itemHistoryErr != nil {
		h.log.Error("activity item history", "err", itemHistoryErr)
		itemHistory = map[primitive.ObjectID]bool{}
		for _, item := range items {
			itemHistory[item.ID] = true
		}
	}
	blockedItemRevert := &revertInfo{Enabled: false, Reason: "This item has bills or sales — sold stock is never deleted."}

	events := make([]activityEvent, 0, len(invoices)+len(payments)+len(customers)+len(items)+len(notes))
	for _, inv := range invoices {
		tone := "accent"
		switch inv.Status {
		case "paid":
			tone = "good"
		case "void":
			tone = "neutral"
		case "partial":
			tone = "warn"
		}
		// A voided bill has already been reverted: no button. A bill with any
		// payment (paid or partial) can never be voided; the repo enforces it,
		// the hint just shows it before the click.
		var rev *revertInfo
		switch {
		case inv.Status == "void":
		case inv.PaidPaise != 0:
			rev = &revertInfo{Enabled: false, Reason: "Payment collected on this bill — it cannot be reverted."}
		default:
			rev = &revertInfo{Enabled: true}
		}
		events = append(events, activityEvent{
			ID: "inv-" + inv.ID.Hex(), Type: "bills",
			Title:  inv.CustomerSnapshot.Name + " · " + inv.Number,
			Detail: "Bill " + inv.Status,
			Date:   inv.IssuedAt, Href: "/invoices/" + inv.ID.Hex(),
			AmountPaise: inv.TotalPaise, Tone: tone,
			Revert: rev,
		})
	}
	for _, p := range payments {
		detail := "Kept as advance"
		if len(p.Allocations) > 0 {
			detail = "Applied to " + strconv.Itoa(len(p.Allocations)) + " bill(s)"
		}
		events = append(events, activityEvent{
			ID: "pay-" + p.ID.Hex(), Type: "payments",
			Title:  names[p.CustomerID.Hex()] + " · " + p.Mode,
			Detail: detail, Date: p.ReceivedAt,
			Href:        "/customers/" + p.CustomerID.Hex(),
			AmountPaise: p.AmountPaise, Tone: "good",
		})
	}
	for _, c := range customers {
		rev := &revertInfo{Enabled: true}
		if history[c.ID] {
			rev = blockedCustomerRevert
		}
		events = append(events, activityEvent{
			ID: "cus-" + c.ID.Hex(), Type: "customers",
			Title: c.Name, Detail: "Customer added", Date: c.CreatedAt,
			Href: "/customers/" + c.ID.Hex(), Tone: "neutral",
			Revert: rev,
		})
	}
	for _, item := range items {
		tone := "neutral"
		if item.QtyOnHand <= item.LowStockThreshold {
			tone = "warn"
		}
		rev := &revertInfo{Enabled: true}
		if itemHistory[item.ID] {
			rev = blockedItemRevert
		}
		events = append(events, activityEvent{
			ID: "item-" + item.ID.Hex(), Type: "stock",
			Title: item.Name, Detail: "Stock item", Date: item.CreatedAt,
			Href: "/stock", Tone: tone,
			Revert: rev,
		})
	}
	for _, note := range notes {
		body := note.Body
		if len([]rune(body)) > 120 {
			body = string([]rune(body)[:120]) + "…"
		}
		events = append(events, activityEvent{
			ID: "note-" + note.ID.Hex(), Type: "notes",
			Title: names[note.CustomerID.Hex()], Detail: body, Date: note.CreatedAt,
			Href: "/customers/" + note.CustomerID.Hex(), Tone: "neutral",
		})
	}

	sort.Slice(events, func(i, j int) bool { return events[i].Date.After(events[j].Date) })
	if filter != "" && filter != "all" {
		filtered := events[:0]
		for _, event := range events {
			if event.Type == filter {
				filtered = append(filtered, event)
			}
		}
		events = filtered
	}
	if len(events) > limit {
		events = events[:limit]
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}
