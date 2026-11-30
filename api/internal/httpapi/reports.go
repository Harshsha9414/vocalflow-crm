package httpapi

import (
	"context"
	"encoding/csv"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"vocalflow/api/internal/models"
)

var ist = time.FixedZone("IST", 5*3600+30*60)

func periodRange(period string, now time.Time) (time.Time, time.Time, string) {
	n := now.In(ist)
	dayStart := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, ist)

	switch period {
	case "yesterday":
		return dayStart.AddDate(0, 0, -1), dayStart, "कल की बिक्री"
	case "week":
		wd := (int(n.Weekday()) + 6) % 7 // Monday = 0
		return dayStart.AddDate(0, 0, -wd), n, "इस हफ्ते की बिक्री"
	case "month":
		return time.Date(n.Year(), n.Month(), 1, 0, 0, 0, 0, ist), n, "इस महीने की बिक्री"
	case "year":
		y := n.Year()
		if n.Month() < time.April {
			y--
		}
		return time.Date(y, time.April, 1, 0, 0, 0, 0, ist), n, "इस साल की बिक्री"
	default:
		return dayStart, n, "आज की बिक्री"
	}
}

func (vc *voiceConn) answerSales(ctx context.Context, period string) {
	vc.resetFailure(ctx)
	from, to, label := periodRange(period, time.Now())
	summary, err := vc.h.repo.SalesSummary(ctx, vc.business.ID, from, to)
	if err != nil {
		vc.h.log.Error("sales summary", "err", err)
		vc.fail("INTERNAL", "बिक्री नहीं निकाल पाए।", "Could not total the sales.", true)
		return
	}

	speech := fmt.Sprintf("%s %s हुई, %d बिल।", label, formatINR(summary.TotalPaise), summary.Count)
	if summary.Count == 0 {
		speech = label + " अभी तक नहीं हुई।"
	}

	_ = vc.send(map[string]any{
		"type": "answer", "kind": "sales", "period": period, "label_hi": label,
		"total_paise": summary.TotalPaise, "count": summary.Count,
		"speech_hi": speech,
		"speech_en": fmt.Sprintf("%s: %s across %d bills.", period, formatINR(summary.TotalPaise), summary.Count),
	})
}

func (vc *voiceConn) answerStock(ctx context.Context, itemName string) {
	vc.resetFailure(ctx)
	if strings.TrimSpace(itemName) == "" {
		_ = vc.send(map[string]any{
			"type":        "clarify",
			"question_hi": "किस चीज़ का स्टॉक देखना है? जैसे “कितना गेहूँ बचा है”।",
			"question_en": "Which item's stock? For example \"how much wheat is left\".",
			"options":     []any{},
		})
		return
	}

	items, err := vc.h.repo.ListItems(ctx, vc.business.ID, 500)
	if err != nil {
		vc.fail("INTERNAL", "स्टॉक नहीं पढ़ पाए।", "Could not read stock.", true)
		return
	}
	item, candidates := matchItem(items, itemName)
	if item == nil {
		if len(candidates) > 1 {
			vc.fail("ITEM_AMBIGUOUS", "कौन सा आइटम? "+candidates[0].Name+" या "+candidates[1].Name+"?", "Which item?", true)
			return
		}
		vc.fail("ITEM_NOT_FOUND", itemName+" स्टॉक में नहीं है।", itemName+" is not in stock.", true)
		return
	}

	speech := fmt.Sprintf("%s का स्टॉक %s %s बचा है।", item.Name, formatQty(item.QtyOnHand), item.Unit)
	if item.QtyOnHand <= item.LowStockThreshold {
		speech += " यह कम हो रहा है।"
	}

	_ = vc.send(map[string]any{
		"type": "answer", "kind": "stock",
		"item": map[string]any{"id": item.ID.Hex(), "name": item.Name},
		"qty":  item.QtyOnHand, "unit": item.Unit,
		"low":       item.QtyOnHand <= item.LowStockThreshold,
		"speech_hi": speech,
		"speech_en": fmt.Sprintf("%s has %s %s left.", item.Name, formatQty(item.QtyOnHand), item.Unit),
	})
}

func (vc *voiceConn) answerLowStock(ctx context.Context) {
	vc.resetFailure(ctx)
	items, err := vc.h.repo.ListItems(ctx, vc.business.ID, 500)
	if err != nil {
		vc.fail("INTERNAL", "स्टॉक नहीं पढ़ पाए।", "Could not read stock.", true)
		return
	}

	low := make([]models.Item, 0, 8)
	for _, it := range items {
		if it.QtyOnHand <= it.LowStockThreshold {
			low = append(low, it)
		}
	}
	sort.Slice(low, func(a, b int) bool { return low[a].QtyOnHand < low[b].QtyOnHand })

	top := low
	if len(top) > 3 {
		top = top[:3]
	}

	list := make([]map[string]any, 0, len(top))
	parts := make([]string, 0, len(top))
	for _, it := range top {
		list = append(list, map[string]any{"name": it.Name, "qty": it.QtyOnHand, "unit": it.Unit})
		parts = append(parts, fmt.Sprintf("%s %s %s", it.Name, formatQty(it.QtyOnHand), it.Unit))
	}

	speech := "अभी कुछ कम नहीं है।"
	if len(parts) > 0 {
		speech = "ये चीज़ें कम हो रही हैं — " + strings.Join(parts, ", ") + "।"
	}

	_ = vc.send(map[string]any{
		"type": "answer", "kind": "low_stock", "items": list,
		"count": len(low), "speech_hi": speech, "speech_en": speech,
	})
}

// --- REST -----------------------------------------------------------------

func (h *Handlers) querySales(w http.ResponseWriter, r *http.Request) {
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

	period := r.URL.Query().Get("period")
	if period == "" {
		period = "today"
	}
	from, to, label := periodRange(period, time.Now())
	summary, err := h.repo.SalesSummary(r.Context(), *user.BusinessID, from, to)
	if err != nil {
		h.log.Error("sales summary", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not total the sales.", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"period": period, "label_hi": label, "from": from, "to": to,
		"total_paise": summary.TotalPaise, "count": summary.Count,
	})
}

func (h *Handlers) queryStock(w http.ResponseWriter, r *http.Request) {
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
	items, err := h.repo.ListItems(r.Context(), *user.BusinessID, 500)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not read stock.", nil)
		return
	}
	item, _ := matchItem(items, r.URL.Query().Get("item"))
	if item == nil {
		writeError(w, http.StatusNotFound, "ITEM_NOT_FOUND", "Item not found.", nil)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (h *Handlers) queryLowStock(w http.ResponseWriter, r *http.Request) {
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
	items, err := h.repo.ListItems(r.Context(), *user.BusinessID, 500)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not read stock.", nil)
		return
	}
	low := make([]models.Item, 0, 8)
	for _, it := range items {
		if it.QtyOnHand <= it.LowStockThreshold {
			low = append(low, it)
		}
	}
	sort.Slice(low, func(a, b int) bool { return low[a].QtyOnHand < low[b].QtyOnHand })
	writeJSON(w, http.StatusOK, map[string]any{"items": low})
}

// --- export ---------------------------------------------------------------

func writeCSV(w http.ResponseWriter, filename string, header []string, rows [][]string) {
	var b strings.Builder
	cw := csv.NewWriter(&b)
	_ = cw.Write(header)
	for _, r := range rows {
		safe := make([]string, len(r))
		for i, cell := range r {
			safe[i] = csvSafe(cell)
		}
		_ = cw.Write(safe)
	}
	cw.Flush()

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.WriteHeader(http.StatusOK)
	// UTF-8 BOM so Excel opens Devanagari correctly instead of mojibake.
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})
	_, _ = w.Write([]byte(b.String()))
}

// csvSafe prevents spreadsheet formula injection from user-controlled names.
// Negative numeric values stay numeric; leading formula characters are escaped.
func csvSafe(value string) string {
	if value == "" {
		return value
	}
	switch value[0] {
	case '=', '+', '@', '\t', '\r':
		return "'" + value
	case '-':
		if len(value) == 1 || value[1] < '0' || value[1] > '9' {
			return "'" + value
		}
	}
	return value
}

func inrPlain(paise int64) string {
	return fmt.Sprintf("%.2f", float64(paise)/100)
}

func (h *Handlers) exportCustomers(w http.ResponseWriter, r *http.Request) {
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
	list, err := h.repo.ListCustomers(r.Context(), *user.BusinessID, 1000)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not export customers.", nil)
		return
	}
	rows := make([][]string, 0, len(list))
	for _, c := range list {
		phone := ""
		if c.Phone != nil {
			phone = *c.Phone
		}
		addr := c.Address.Line1
		if c.Address.City != "" {
			addr = strings.TrimSpace(addr + " " + c.Address.City)
		}
		rows = append(rows, []string{
			c.Name, phone, c.Email, addr, inrPlain(c.BalancePaise),
			c.CreatedAt.Format("2006-01-02 15:04"),
		})
	}
	writeCSV(w, "vocalflow-customers.csv",
		[]string{"Name", "Phone", "Email", "Address", "Balance (INR)", "Created At"}, rows)
}

func (h *Handlers) exportItems(w http.ResponseWriter, r *http.Request) {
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
	list, err := h.repo.ListItems(r.Context(), *user.BusinessID, 1000)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not export stock.", nil)
		return
	}
	rows := make([][]string, 0, len(list))
	for _, it := range list {
		rows = append(rows, []string{
			it.Name, it.Unit, formatQty(it.QtyOnHand),
			inrPlain(it.CostPricePaise), inrPlain(it.SellPricePaise),
			fmt.Sprintf("%.2f", float64(it.GSTRateBP)/100), formatQty(it.LowStockThreshold),
		})
	}
	writeCSV(w, "vocalflow-items.csv",
		[]string{"Item", "Unit", "Qty On Hand", "Cost/Unit (INR)", "Sell/Unit (INR)", "GST %", "Low Stock At"}, rows)
}

func (h *Handlers) exportInvoices(w http.ResponseWriter, r *http.Request) {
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
	list, err := h.repo.ListInvoices(r.Context(), *user.BusinessID, 1000)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not export invoices.", nil)
		return
	}
	rows := make([][]string, 0, len(list))
	for _, inv := range list {
		rows = append(rows, []string{
			inv.Number, inv.IssuedAt.Format("2006-01-02 15:04"), inv.CustomerSnapshot.Name,
			inrPlain(inv.SubtotalPaise), inrPlain(inv.TaxPaise), inrPlain(inv.TotalPaise), inv.Status,
		})
	}
	writeCSV(w, "vocalflow-invoices.csv",
		[]string{"Number", "Date", "Customer", "Subtotal (INR)", "Tax (INR)", "Total (INR)", "Status"}, rows)
}

// --- demo -----------------------------------------------------------------

func (h *Handlers) seedDemo(w http.ResponseWriter, r *http.Request) {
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
	items, customers, err := h.repo.SeedDemo(r.Context(), *user.BusinessID)
	if err != nil {
		h.log.Error("seed demo", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not load demo data.", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "customers": customers})
}

func (h *Handlers) purgeDemo(w http.ResponseWriter, r *http.Request) {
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
	count, err := h.repo.CountInvoices(r.Context(), *user.BusinessID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not check invoices.", nil)
		return
	}
	if count > 0 {
		writeError(w, http.StatusConflict, "DEMO_IN_USE",
			"Cannot remove demo data after billing. Void the bills first.", nil)
		return
	}
	if err := h.repo.PurgeDemo(r.Context(), *user.BusinessID); err != nil {
		h.log.Error("purge demo", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not remove demo data.", nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
