package httpapi

import (
	"net/http"
	"sort"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson/primitive"

	"vocalflow/api/internal/models"
)

type analyticsKPIs struct {
	SalesPaise         int64 `json:"sales_paise"`
	PreviousSalesPaise int64 `json:"previous_sales_paise"`
	SalesDeltaPct      int   `json:"sales_delta_pct"`
	CollectedPaise     int64 `json:"collected_paise"`
	OutstandingPaise   int64 `json:"outstanding_paise"`
	OverduePaise       int64 `json:"overdue_paise"`
	GSTPaise           int64 `json:"gst_paise"`
	StockValuePaise    int64 `json:"stock_value_paise"`
	AverageBillPaise   int64 `json:"average_bill_paise"`
	Bills              int   `json:"bills"`
	Customers          int   `json:"customers"`
	NewCustomers       int   `json:"new_customers"`
	RepeatCustomers    int   `json:"repeat_customers"`
	LowStock           int   `json:"low_stock"`
	OutOfStock         int   `json:"out_of_stock"`
	Payments           int   `json:"payments"`
	UnpaidBills        int   `json:"unpaid_bills"`
}

type analyticsPoint struct {
	Label string `json:"label"`
	Value int64  `json:"value"`
}

type analyticsAging struct {
	Label string `json:"label"`
	Value int64  `json:"value"`
	Count int    `json:"count"`
}

type analyticsCustomer struct {
	ID         string `json:"id,omitempty"`
	Name       string `json:"name"`
	SalesPaise int64  `json:"sales_paise"`
	DuePaise   int64  `json:"due_paise"`
	Bills      int    `json:"bills"`
}

type analyticsItem struct {
	Name         string  `json:"name"`
	Qty          float64 `json:"qty"`
	Unit         string  `json:"unit"`
	RevenuePaise int64   `json:"revenue_paise"`
}

type analyticsMode struct {
	Mode        string `json:"mode"`
	AmountPaise int64  `json:"amount_paise"`
	Count       int    `json:"count"`
}

type analyticsGST struct {
	TaxablePaise int64 `json:"taxable_paise"`
	CGSTPaise    int64 `json:"cgst_paise"`
	SGSTPaise    int64 `json:"sgst_paise"`
	IGSTPaise    int64 `json:"igst_paise"`
}

type analyticsInventory struct {
	StockValuePaise int64           `json:"stock_value_paise"`
	LowStock        []analyticsItem `json:"low_stock"`
	OutOfStock      []analyticsItem `json:"out_of_stock"`
	DeadStock       []analyticsItem `json:"dead_stock"`
}

type analyticsResponse struct {
	Range            string              `json:"range"`
	From             time.Time           `json:"from"`
	To               time.Time           `json:"to"`
	KPIs             analyticsKPIs       `json:"kpis"`
	SalesSeries      []analyticsPoint    `json:"sales_series"`
	CollectionSeries []analyticsPoint    `json:"collection_series"`
	Aging            []analyticsAging    `json:"aging"`
	TopCustomers     []analyticsCustomer `json:"top_customers"`
	TopItems         []analyticsItem     `json:"top_items"`
	PaymentModes     []analyticsMode     `json:"payment_modes"`
	GST              analyticsGST        `json:"gst"`
	Inventory        analyticsInventory  `json:"inventory"`
	GeneratedAt      time.Time           `json:"generated_at"`
}

func parseRange(raw string) (string, time.Time, time.Time) {
	now := time.Now().UTC()
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "7d", "7":
		return "7d", startOfDay(now.AddDate(0, 0, -6)), now
	case "90d", "90":
		return "90d", startOfDay(now.AddDate(0, 0, -89)), now
	case "12m", "365d", "1y":
		return "12m", startOfMonth(now.AddDate(0, -11, 0)), now
	default:
		return "30d", startOfDay(now.AddDate(0, 0, -29)), now
	}
}

func startOfDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func startOfMonth(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

func (h *Handlers) analytics(w http.ResponseWriter, r *http.Request) {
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
	business, err := h.repo.BusinessByID(r.Context(), *user.BusinessID)
	if err != nil {
		writeError(w, http.StatusConflict, "ONBOARDING_REQUIRED", "Business not found.", nil)
		return
	}

	rangeID, from, to := parseRange(r.URL.Query().Get("range"))
	duration := to.Sub(from)
	previousFrom := from.Add(-duration)

	invoices, err := h.repo.ListInvoices(r.Context(), business.ID, 1000)
	if err != nil {
		h.log.Error("analytics invoices", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not load analytics.", nil)
		return
	}
	payments, err := h.repo.ListPayments(r.Context(), business.ID, 500)
	if err != nil {
		h.log.Error("analytics payments", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not load analytics.", nil)
		return
	}
	customers, err := h.repo.ListCustomers(r.Context(), business.ID, 1000)
	if err != nil {
		h.log.Error("analytics customers", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not load analytics.", nil)
		return
	}
	items, err := h.repo.ListItems(r.Context(), business.ID, 1000)
	if err != nil {
		h.log.Error("analytics items", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not load analytics.", nil)
		return
	}

	out := analyticsResponse{
		Range:       rangeID,
		From:        from,
		To:          to,
		GeneratedAt: time.Now().UTC(),
		KPIs: analyticsKPIs{
			Customers: len(customers),
		},
		SalesSeries:      []analyticsPoint{},
		CollectionSeries: []analyticsPoint{},
		Aging:            agingBuckets(),
		TopCustomers:     []analyticsCustomer{},
		TopItems:         []analyticsItem{},
		PaymentModes:     []analyticsMode{},
		Inventory: analyticsInventory{
			LowStock:   []analyticsItem{},
			OutOfStock: []analyticsItem{},
			DeadStock:  []analyticsItem{},
		},
	}

	// Series buckets.
	bucketKey := func(t time.Time) string {
		if rangeID == "12m" {
			return t.Format("2006-01")
		}
		return t.Format("2006-01-02")
	}
	series := map[string]int64{}
	collections := map[string]int64{}
	seriesLabels := map[string]string{}
	collectionsLabels := map[string]string{}
	seriesOrder := []string{}

	cursor := startOfMonth(from)
	if rangeID != "12m" {
		cursor = startOfDay(from)
	}
	for !cursor.After(to) {
		key := bucketKey(cursor)
		series[key] = 0
		collections[key] = 0
		seriesOrder = append(seriesOrder, key)
		if rangeID == "12m" {
			seriesLabels[key] = cursor.Format("Jan 06")
		} else {
			seriesLabels[key] = cursor.Format("02 Jan")
		}
		collectionsLabels[key] = seriesLabels[key]
		if rangeID == "12m" {
			cursor = cursor.AddDate(0, 1, 0)
		} else {
			cursor = cursor.AddDate(0, 0, 1)
		}
	}

	customerByID := make(map[primitive.ObjectID]models.Customer, len(customers))
	for _, customer := range customers {
		customerByID[customer.ID] = customer
		out.KPIs.OutstandingPaise += max64(0, customer.BalancePaise)
		if customer.CreatedAt.After(from) || customer.CreatedAt.Equal(from) {
			out.KPIs.NewCustomers++
		}
	}

	salesByCustomer := map[primitive.ObjectID]*analyticsCustomer{}
	billsByCustomer := map[primitive.ObjectID]int{}
	itemsByName := map[string]*analyticsItem{}
	soldItemIDs := map[primitive.ObjectID]bool{}

	for _, invoice := range invoices {
		issued := invoice.IssuedAt.UTC()
		if invoice.Status == "void" {
			continue
		}
		due := max64(0, invoice.ReceivablePaise-invoice.PaidPaise)
		if due > 0 {
			days := int(to.Sub(issued) / (24 * time.Hour))
			index := 0
			if days > 30 {
				index = 1
			}
			if days > 60 {
				index = 2
			}
			if days > 90 {
				index = 3
			}
			if days > 30 {
				out.KPIs.OverduePaise += due
			}
			out.Aging[index].Value += due
			out.Aging[index].Count++
		}
		if issued.Before(from) {
			continue
		}
		key := bucketKey(issued)
		if _, ok := series[key]; ok {
			series[key] += invoice.TotalPaise
		}
		out.KPIs.SalesPaise += invoice.TotalPaise
		out.KPIs.GSTPaise += invoice.TaxPaise
		out.KPIs.Bills++
		out.GST.TaxablePaise += invoice.SubtotalPaise
		out.GST.CGSTPaise += invoice.CGSTPaise
		out.GST.SGSTPaise += invoice.SGSTPaise
		out.GST.IGSTPaise += invoice.IGSTPaise

		billsByCustomer[invoice.CustomerID]++
		entry := salesByCustomer[invoice.CustomerID]
		if entry == nil {
			entry = &analyticsCustomer{ID: invoice.CustomerID.Hex(), Name: invoice.CustomerSnapshot.Name}
			salesByCustomer[invoice.CustomerID] = entry
		}
		if entry.Name == "" {
			entry.Name = invoice.CustomerSnapshot.Name
		}
		entry.SalesPaise += invoice.TotalPaise
		entry.Bills++

		for _, line := range invoice.Lines {
			if !line.ItemID.IsZero() {
				soldItemIDs[line.ItemID] = true
			}
			item := itemsByName[line.Name]
			if item == nil {
				item = &analyticsItem{Name: line.Name, Unit: line.Unit}
				itemsByName[line.Name] = item
			}
			item.Qty += line.Qty
			item.RevenuePaise += line.LineTotalPaise
		}
	}

	// Previous-period sales.
	for _, invoice := range invoices {
		if invoice.Status == "void" {
			continue
		}
		issued := invoice.IssuedAt.UTC()
		if issued.Before(previousFrom) || !issued.Before(from) {
			continue
		}
		out.KPIs.PreviousSalesPaise += invoice.TotalPaise
	}
	if out.KPIs.PreviousSalesPaise > 0 {
		out.KPIs.SalesDeltaPct = int(((out.KPIs.SalesPaise - out.KPIs.PreviousSalesPaise) * 100) / out.KPIs.PreviousSalesPaise)
	}

	// Collections and payment modes.
	for _, payment := range payments {
		received := payment.ReceivedAt.UTC()
		if received.Before(from) || received.After(to) {
			continue
		}
		key := bucketKey(received)
		if _, ok := collections[key]; ok {
			collections[key] += payment.AmountPaise
		}
		out.KPIs.CollectedPaise += payment.AmountPaise
		out.KPIs.Payments++
		found := false
		for i := range out.PaymentModes {
			if out.PaymentModes[i].Mode == payment.Mode {
				out.PaymentModes[i].AmountPaise += payment.AmountPaise
				out.PaymentModes[i].Count++
				found = true
				break
			}
		}
		if !found {
			out.PaymentModes = append(out.PaymentModes, analyticsMode{Mode: payment.Mode, AmountPaise: payment.AmountPaise, Count: 1})
		}
	}
	sort.Slice(out.PaymentModes, func(i, j int) bool { return out.PaymentModes[i].AmountPaise > out.PaymentModes[j].AmountPaise })

	for _, key := range seriesOrder {
		out.SalesSeries = append(out.SalesSeries, analyticsPoint{Label: seriesLabels[key], Value: series[key]})
		out.CollectionSeries = append(out.CollectionSeries, analyticsPoint{Label: collectionsLabels[key], Value: collections[key]})
	}

	for id, entry := range salesByCustomer {
		if customer, ok := customerByID[id]; ok && customer.BalancePaise > 0 {
			entry.DuePaise = customer.BalancePaise
		}
		if billsByCustomer[id] >= 2 {
			out.KPIs.RepeatCustomers++
		}
		out.TopCustomers = append(out.TopCustomers, *entry)
	}
	sort.Slice(out.TopCustomers, func(i, j int) bool { return out.TopCustomers[i].SalesPaise > out.TopCustomers[j].SalesPaise })
	if len(out.TopCustomers) > 8 {
		out.TopCustomers = out.TopCustomers[:8]
	}

	for _, item := range itemsByName {
		out.TopItems = append(out.TopItems, *item)
	}
	sort.Slice(out.TopItems, func(i, j int) bool { return out.TopItems[i].RevenuePaise > out.TopItems[j].RevenuePaise })
	if len(out.TopItems) > 8 {
		out.TopItems = out.TopItems[:8]
	}

	for _, item := range items {
		unitValue := max64(0, item.CostPricePaise)
		if unitValue == 0 {
			unitValue = max64(0, item.SellPricePaise)
		}
		value := int64(float64(item.QtyOnHand) * float64(unitValue))
		out.Inventory.StockValuePaise += value
		line := analyticsItem{Name: item.Name, Qty: item.QtyOnHand, Unit: item.Unit, RevenuePaise: int64(value)}
		if item.QtyOnHand <= 0 {
			out.Inventory.OutOfStock = append(out.Inventory.OutOfStock, line)
			out.KPIs.OutOfStock++
		} else if item.QtyOnHand <= item.LowStockThreshold {
			out.Inventory.LowStock = append(out.Inventory.LowStock, line)
			out.KPIs.LowStock++
		}
		if item.QtyOnHand > 0 && !soldItemIDs[item.ID] {
			out.Inventory.DeadStock = append(out.Inventory.DeadStock, line)
		}
	}
	out.KPIs.StockValuePaise = out.Inventory.StockValuePaise

	// Unpaid count should reflect current invoices, not only the selected range.
	out.KPIs.UnpaidBills = 0
	for _, invoice := range invoices {
		if invoice.Status != "void" && max64(0, invoice.ReceivablePaise-invoice.PaidPaise) > 0 {
			out.KPIs.UnpaidBills++
		}
	}

	out.KPIs.AverageBillPaise = out.KPIs.SalesPaise / int64(maxInt(1, out.KPIs.Bills))
	_ = business

	writeJSON(w, http.StatusOK, out)
}

func agingBuckets() []analyticsAging {
	return []analyticsAging{
		{Label: "0–30 days"},
		{Label: "31–60 days"},
		{Label: "61–90 days"},
		{Label: "90+ days"},
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
