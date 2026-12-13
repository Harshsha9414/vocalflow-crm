package tools

import (
	"context"
	"sort"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson/primitive"

	"vocalflow/api/internal/match"
	"vocalflow/api/internal/models"
	"vocalflow/api/internal/repo"
)

// RepoCRM is the read-only adapter over the existing repository. It exposes no
// write method, so the tool registry physically cannot mutate the ledger.
type RepoCRM struct {
	repo *repo.Repo
}

func NewRepoCRM(r *repo.Repo) *RepoCRM { return &RepoCRM{repo: r} }

func (c *RepoCRM) FindCustomer(ctx context.Context, businessID, name string) (Customer, []Customer, error) {
	id, err := primitive.ObjectIDFromHex(businessID)
	if err != nil {
		return Customer{}, nil, err
	}
	customers, err := c.repo.ListCustomers(ctx, id, 500)
	if err != nil {
		return Customer{}, nil, err
	}

	visible := make([]models.Customer, 0, len(customers))
	names := make([]string, 0, len(customers))
	for _, cu := range customers {
		if cu.IsWalkin {
			continue
		}
		visible = append(visible, cu)
		names = append(names, cu.Name)
	}

	// Same resolver as the legacy path: exact, then prefix, then phonetic. It
	// returns candidates; it never decides between them.
	ranked := match.Rank(names, name, 5)
	if len(ranked) == 0 {
		return Customer{}, nil, nil
	}
	if ranked[0].Tier == 1 {
		exact := toCustomer(visible[ranked[0].Index])
		// An exact match that is also the prefix of another customer ("aman"
		// vs "aman sharma") is ambiguous even though it resolves: the owner
		// said a name that two records claim. Both go back as candidates so
		// the caller asks instead of guessing.
		lower := strings.ToLower(strings.TrimSpace(name))
		if lower != "" {
			for i, cu := range visible {
				if i == ranked[0].Index {
					continue
				}
				if strings.HasPrefix(strings.ToLower(cu.Name), lower+" ") {
					out := []Customer{exact}
					for j, other := range visible {
						if j == ranked[0].Index || !strings.HasPrefix(strings.ToLower(other.Name), lower+" ") {
							continue
						}
						out = append(out, toCustomer(other))
					}
					return Customer{}, out, nil
				}
			}
		}
		return exact, nil, nil
	}
	out := make([]Customer, 0, len(ranked))
	for _, c := range ranked {
		out = append(out, toCustomer(visible[c.Index]))
	}
	return Customer{}, out, nil
}

func (c *RepoCRM) FindItem(ctx context.Context, businessID, name string) (Item, []Item, error) {
	id, err := primitive.ObjectIDFromHex(businessID)
	if err != nil {
		return Item{}, nil, err
	}
	items, err := c.repo.ListItems(ctx, id, 500)
	if err != nil {
		return Item{}, nil, err
	}

	names := make([]string, 0, len(items))
	for _, it := range items {
		names = append(names, it.Name)
	}
	ranked := match.Rank(names, name, 5)
	if len(ranked) == 0 {
		return Item{}, nil, nil
	}
	if ranked[0].Tier == 1 {
		return toItem(items[ranked[0].Index]), nil, nil
	}
	out := make([]Item, 0, len(ranked))
	for _, c := range ranked {
		out = append(out, toItem(items[c.Index]))
	}
	return Item{}, out, nil
}

func (c *RepoCRM) LowStock(ctx context.Context, businessID string) ([]Item, error) {
	id, err := primitive.ObjectIDFromHex(businessID)
	if err != nil {
		return nil, err
	}
	items, err := c.repo.ListItems(ctx, id, 500)
	if err != nil {
		return nil, err
	}
	var out []Item
	for _, it := range items {
		if it.LowStockThreshold > 0 && it.QtyOnHand <= it.LowStockThreshold {
			out = append(out, toItem(it))
		}
	}
	return out, nil
}

func (c *RepoCRM) FindInvoice(ctx context.Context, businessID, number, customer string) (InvoiceRef, []InvoiceRef, error) {
	id, err := primitive.ObjectIDFromHex(businessID)
	if err != nil {
		return InvoiceRef{}, nil, err
	}
	invoices, err := c.repo.ListInvoices(ctx, id, 500)
	if err != nil {
		return InvoiceRef{}, nil, err
	}
	var candidates []InvoiceRef
	for _, inv := range invoices {
		if inv.Status == "void" {
			continue
		}
		if number != "" && strings.HasSuffix(strings.ToLower(inv.Number), strings.ToLower(number)) {
			return toInvoice(inv), nil, nil
		}
		if customer != "" && strings.EqualFold(inv.CustomerSnapshot.Name, customer) {
			candidates = append(candidates, toInvoice(inv))
		}
	}
	if len(candidates) > 5 {
		candidates = candidates[:5]
	}
	return InvoiceRef{}, candidates, nil
}

func toInvoice(inv models.Invoice) InvoiceRef {
	return InvoiceRef{
		ID: inv.ID.Hex(), Number: inv.Number, CustomerName: inv.CustomerSnapshot.Name,
		Status: inv.Status, TotalPaise: inv.TotalPaise, PaidPaise: inv.PaidPaise,
	}
}

func toCustomer(c models.Customer) Customer {
	phone := ""
	if c.Phone != nil {
		phone = *c.Phone
	}
	return Customer{ID: c.ID.Hex(), Name: c.Name, Phone: phone, BalancePaise: c.BalancePaise}
}

func toItem(it models.Item) Item {
	return Item{
		ID: it.ID.Hex(), Name: it.Name, Unit: it.Unit,
		SellingPaise: it.SellPricePaise, StockQty: it.QtyOnHand,
		LowAt: it.LowStockThreshold,
	}
}

func (c *RepoCRM) OutstandingInvoices(ctx context.Context, businessID, customerID string) ([]OpenInvoice, error) {
	biz, err := primitive.ObjectIDFromHex(businessID)
	if err != nil {
		return nil, err
	}
	cust, err := primitive.ObjectIDFromHex(customerID)
	if err != nil {
		return nil, err
	}
	invoices, err := c.repo.OutstandingInvoices(ctx, biz, cust)
	if err != nil {
		return nil, err
	}
	out := make([]OpenInvoice, 0, len(invoices))
	for _, inv := range invoices {
		out = append(out, OpenInvoice{
			ID: inv.ID.Hex(), Number: inv.Number,
			ReceivablePaise: inv.ReceivablePaise, PaidPaise: inv.PaidPaise,
			IssuedAt: inv.IssuedAt, Status: inv.Status,
		})
	}
	return out, nil
}

func (c *RepoCRM) FindPayment(ctx context.Context, businessID, customerID string, amountPaise int64) (PaymentRef, []PaymentRef, error) {
	biz, err := primitive.ObjectIDFromHex(businessID)
	if err != nil {
		return PaymentRef{}, nil, err
	}
	cust, err := primitive.ObjectIDFromHex(customerID)
	if err != nil {
		return PaymentRef{}, nil, err
	}
	payments, err := c.repo.ListPayments(ctx, biz, 500)
	if err != nil {
		return PaymentRef{}, nil, err
	}

	var candidates []PaymentRef
	for _, p := range payments {
		if p.Voided || p.CustomerID != cust {
			continue
		}
		ref := PaymentRef{ID: p.ID.Hex(), AmountPaise: p.AmountPaise, Mode: p.Mode, ReceivedAt: p.ReceivedAt}
		if amountPaise > 0 && p.AmountPaise != amountPaise {
			continue
		}
		candidates = append(candidates, ref)
	}
	if len(candidates) == 0 {
		return PaymentRef{}, nil, nil
	}
	// Most recent receipt wins when the owner named an amount.
	best := candidates[0]
	for _, c := range candidates[1:] {
		if c.ReceivedAt.After(best.ReceivedAt) {
			best = c
		}
	}
	if len(candidates) > 1 && amountPaise == 0 {
		return PaymentRef{}, candidates, nil
	}
	return best, nil, nil
}

func (c *RepoCRM) CustomerLedger(ctx context.Context, businessID, customerID string) ([]LedgerRow, error) {
	biz, err := primitive.ObjectIDFromHex(businessID)
	if err != nil {
		return nil, err
	}
	cust, err := primitive.ObjectIDFromHex(customerID)
	if err != nil {
		return nil, err
	}
	entries, err := c.repo.Statement(ctx, biz, cust)
	if err != nil {
		return nil, err
	}
	out := make([]LedgerRow, 0, len(entries))
	for _, e := range entries {
		out = append(out, LedgerRow{EntryType: e.EntryType, Reason: e.Reason, AmountPaise: e.AmountPaise, CreatedAt: e.CreatedAt})
	}
	return out, nil
}

func (c *RepoCRM) PendingReceivables(ctx context.Context, businessID string, limit int) ([]CustomerDue, int64, error) {
	biz, err := primitive.ObjectIDFromHex(businessID)
	if err != nil {
		return nil, 0, err
	}
	customers, err := c.repo.ListCustomers(ctx, biz, 500)
	if err != nil {
		return nil, 0, err
	}
	dues := make([]CustomerDue, 0, len(customers))
	var total int64
	for _, cu := range customers {
		if cu.IsWalkin || cu.BalancePaise <= 0 {
			continue
		}
		total += cu.BalancePaise
		dues = append(dues, CustomerDue{ID: cu.ID.Hex(), Name: cu.Name, DuePaise: cu.BalancePaise})
	}
	sort.Slice(dues, func(i, j int) bool { return dues[i].DuePaise > dues[j].DuePaise })
	if limit > 0 && len(dues) > limit {
		dues = dues[:limit]
	}
	return dues, total, nil
}

func (c *RepoCRM) TopCustomers(ctx context.Context, businessID string, limit int, _ string) ([]CustomerDue, error) {
	dues, _, err := c.PendingReceivables(ctx, businessID, limit)
	return dues, err
}

func (c *RepoCRM) SalesInRange(ctx context.Context, businessID string, from, to time.Time) (SalesResult, error) {
	biz, err := primitive.ObjectIDFromHex(businessID)
	if err != nil {
		return SalesResult{}, err
	}
	summary, err := c.repo.SalesSummary(ctx, biz, from, to)
	if err != nil {
		return SalesResult{}, err
	}
	return SalesResult{
		TotalPaise: summary.TotalPaise, Count: summary.Count,
		PaidPaise: summary.PaidPaise, UdhaarPaise: summary.UdhaarPaise,
		ReceivedPaise: summary.ReceivedPaise,
	}, nil
}

func (c *RepoCRM) InvoiceByNumber(ctx context.Context, businessID, number string) (InvoiceRef, bool, error) {
	biz, err := primitive.ObjectIDFromHex(businessID)
	if err != nil {
		return InvoiceRef{}, false, err
	}
	invoices, err := c.repo.ListInvoices(ctx, biz, 500)
	if err != nil {
		return InvoiceRef{}, false, err
	}
	needle := strings.ToLower(strings.TrimSpace(number))
	for _, inv := range invoices {
		if strings.HasSuffix(strings.ToLower(inv.Number), needle) {
			return toInvoice(inv), true, nil
		}
	}
	return InvoiceRef{}, false, nil
}
