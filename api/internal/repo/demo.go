package repo

import (
	"context"
	"fmt"
	"math/rand"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"

	"vocalflow/api/internal/billing"
	"vocalflow/api/internal/models"
)

var demoItems = []models.Item{
	{Name: "Gehu", Unit: "kg", UnitKind: "weight", QtyOnHand: 1400, LowStockThreshold: 80, CostPricePaise: 3200, SellPricePaise: 3800, GSTRateBP: 0},
	{Name: "Chawal", Unit: "kg", UnitKind: "weight", QtyOnHand: 1000, LowStockThreshold: 60, CostPricePaise: 4800, SellPricePaise: 5600, GSTRateBP: 500},
	{Name: "Cheeni", Unit: "kg", UnitKind: "weight", QtyOnHand: 700, LowStockThreshold: 40, CostPricePaise: 4200, SellPricePaise: 4800, GSTRateBP: 500},
	{Name: "Atta", Unit: "kg", UnitKind: "weight", QtyOnHand: 900, LowStockThreshold: 50, CostPricePaise: 3000, SellPricePaise: 3600, GSTRateBP: 0},
	{Name: "Toor Dal", Unit: "kg", UnitKind: "weight", QtyOnHand: 500, LowStockThreshold: 30, CostPricePaise: 11000, SellPricePaise: 12500, GSTRateBP: 500},
	{Name: "Refined Oil", Unit: "litre", UnitKind: "volume", QtyOnHand: 420, LowStockThreshold: 24, CostPricePaise: 12500, SellPricePaise: 14000, GSTRateBP: 500},
	{Name: "Chai Patti", Unit: "kg", UnitKind: "weight", QtyOnHand: 300, LowStockThreshold: 10, CostPricePaise: 28000, SellPricePaise: 32000, GSTRateBP: 500},
	{Name: "Namak", Unit: "kg", UnitKind: "weight", QtyOnHand: 600, LowStockThreshold: 20, CostPricePaise: 1200, SellPricePaise: 1800, GSTRateBP: 500},
	{Name: "Sabun", Unit: "piece", UnitKind: "count", QtyOnHand: 500, LowStockThreshold: 24, CostPricePaise: 2500, SellPricePaise: 3500, GSTRateBP: 1800},
	{Name: "Surf", Unit: "piece", UnitKind: "count", QtyOnHand: 300, LowStockThreshold: 16, CostPricePaise: 9000, SellPricePaise: 11000, GSTRateBP: 1800},
	{Name: "Biscuit", Unit: "piece", UnitKind: "count", QtyOnHand: 600, LowStockThreshold: 40, CostPricePaise: 1000, SellPricePaise: 1500, GSTRateBP: 1800},
	{Name: "Masala", Unit: "piece", UnitKind: "count", QtyOnHand: 4, LowStockThreshold: 10, CostPricePaise: 4000, SellPricePaise: 5000, GSTRateBP: 1200},
}

var demoCustomers = []struct {
	Name  string
	Phone string
}{
	{"Rakesh Sharma", "9876543210"},
	{"Sunita Verma", "9812345678"},
	{"Mohan Gupta", "9922334455"},
	{"Anita Devi", "9765432109"},
	{"Imran Khan", "9700112233"},
	{"Kavita Joshi", "9899001122"},
	{"Arjun Patel", "9822113344"},
}

// SeedDemo resets demo records, inserts the catalogue and builds twelve months
// of ledger-consistent bills, payments, stock movements and notes. It is safe to
// call repeatedly; real records are never touched.
func (r *Repo) SeedDemo(ctx context.Context, businessID primitive.ObjectID) (int, int, error) {
	if err := r.PurgeDemo(ctx, businessID); err != nil {
		return 0, 0, err
	}
	business, err := r.BusinessByID(ctx, businessID)
	if err != nil {
		return 0, 0, err
	}

	existingItems, err := r.ListItems(ctx, businessID, 1000)
	if err != nil {
		return 0, 0, err
	}
	taken := make(map[string]bool, len(existingItems))
	for _, it := range existingItems {
		taken[it.NameNormalized] = true
	}

	now := time.Now().UTC()
	items := make([]models.Item, 0, len(demoItems))
	for _, base := range demoItems {
		normalized := normalizeName(base.Name)
		if taken[normalized] {
			continue
		}
		taken[normalized] = true
		base.ID = primitive.NewObjectID()
		base.BusinessID = businessID
		base.NameNormalized = normalized
		base.IsDemo = true
		base.CreatedAt = now
		base.UpdatedAt = now
		items = append(items, base)
	}
	if len(items) > 0 {
		docs := make([]any, len(items))
		for i := range items {
			docs[i] = items[i]
		}
		if _, err := r.db.Collection("items").InsertMany(ctx, docs); err != nil {
			return 0, 0, err
		}
	}

	existingCustomers, err := r.ListCustomers(ctx, businessID, 1000)
	if err != nil {
		return 0, 0, err
	}
	phones := make(map[string]bool, len(existingCustomers))
	for _, c := range existingCustomers {
		if c.Phone != nil {
			phones[*c.Phone] = true
		}
	}

	customers := make([]models.Customer, 0, len(demoCustomers))
	for _, base := range demoCustomers {
		if phones[base.Phone] {
			continue
		}
		phones[base.Phone] = true
		phone := base.Phone
		customers = append(customers, models.Customer{
			ID: primitive.NewObjectID(), BusinessID: businessID,
			Name: base.Name, NameNormalized: normalizeName(base.Name), Phone: &phone,
			IsWalkin: false, IsDemo: true, BalancePaise: 0,
			CreatedVia: "seed", CreatedAt: now.AddDate(0, -11, 0), UpdatedAt: now,
		})
	}
	if len(customers) > 0 {
		docs := make([]any, len(customers))
		for i := range customers {
			docs[i] = customers[i]
		}
		if _, err := r.db.Collection("customers").InsertMany(ctx, docs); err != nil {
			return 0, 0, err
		}
	}

	if len(items) > 0 && len(customers) > 0 {
		if err := r.seedDemoHistory(ctx, business, items, customers); err != nil {
			_ = r.PurgeDemo(ctx, businessID)
			return 0, 0, err
		}
	}

	if _, err := r.db.Collection("businesses").UpdateOne(ctx,
		bson.M{"_id": businessID},
		bson.M{"$set": bson.M{"demo_seeded_at": now, "updated_at": now}},
	); err != nil {
		return 0, 0, err
	}
	return len(items), len(customers), nil
}

func (r *Repo) seedDemoHistory(ctx context.Context, business *models.Business, items []models.Item, customers []models.Customer) error {
	// Keep Masala out of the sales mix so the demo always has a low-stock item.
	saleItems := make([]models.Item, 0, len(items))
	for _, item := range items {
		if item.Name != "Masala" && item.QtyOnHand > 0 {
			saleItems = append(saleItems, item)
		}
	}
	if len(saleItems) == 0 {
		return nil
	}

	rng := rand.New(rand.NewSource(42))
	now := time.Now().UTC()
	modes := []string{"cash", "cash", "cash", "upi", "upi", "bank", "card"}
	seq := 0

	for monthsAgo := 11; monthsAgo >= 0; monthsAgo-- {
		monthStart := time.Date(now.Year(), now.Month(), 1, 11, 0, 0, 0, time.UTC).AddDate(0, -monthsAgo, 0)
		billsThisMonth := 4 + rng.Intn(4)
		for i := 0; i < billsThisMonth; i++ {
			date := time.Date(monthStart.Year(), monthStart.Month(), 2+rng.Intn(25), 10+rng.Intn(8), rng.Intn(60), 0, 0, time.UTC)
			if date.After(now) {
				continue
			}
			customer := customers[rng.Intn(len(customers))]
			lineCount := 1 + rng.Intn(3)
			used := map[primitive.ObjectID]bool{}
			inputs := make([]billing.LineInput, 0, lineCount)
			for j := 0; j < lineCount; j++ {
				item := saleItems[rng.Intn(len(saleItems))]
				if used[item.ID] {
					continue
				}
				used[item.ID] = true
				qty := float64(1 + rng.Intn(6))
				inputs = append(inputs, billing.LineInput{
					ItemID: item.ID.Hex(), Name: item.Name, Qty: qty, Unit: item.Unit,
					AmountMode: "rate", RatePaise: item.SellPricePaise, GSTRateBP: item.GSTRateBP,
				})
			}
			if len(inputs) == 0 {
				continue
			}
			computed, err := billing.Compute(inputs, business.GSTEnabled, business.GSTInclusive, true)
			if err != nil {
				continue
			}

			seq++
			invoiceID := primitive.NewObjectID()
			lines := make([]models.InvoiceLine, 0, len(computed.Lines))
			movements := make([]models.StockMovement, 0, len(computed.Lines))
			for _, line := range computed.Lines {
				itemID, _ := primitive.ObjectIDFromHex(line.ItemID)
				lines = append(lines, models.InvoiceLine{
					ItemID: itemID, Name: line.Name, Qty: line.Qty, Unit: line.Unit,
					AmountMode: line.AmountMode, RatePaise: line.RatePaise, LineAmountPaise: line.LineAmountPaise,
					RateIsDerived: line.RateIsDerived, GSTRateBP: line.GSTRateBP, TaxablePaise: line.TaxablePaise,
					CGSTPaise: line.CGSTPaise, SGSTPaise: line.SGSTPaise, IGSTPaise: line.IGSTPaise,
					LineTotalPaise: line.LineTotalPaise,
				})
				movements = append(movements, models.StockMovement{
					ID: primitive.NewObjectID(), Type: "sale", QtyDelta: -line.Qty, Unit: line.Unit,
					UnitPricePaise: line.RatePaise, TotalPaise: line.LineTotalPaise, Reason: "sale",
					CreatedBy: business.ID, CreatedAt: date,
				})
				movements[len(movements)-1].ItemID = itemID
			}

			inv := &models.Invoice{
				ID: invoiceID, BusinessID: business.ID, FY: billing.FinancialYear(date),
				CustomerID: customer.ID, CustomerSnapshot: models.CustomerSnapshot{Name: customer.Name},
				Lines: lines, GSTEnabled: business.GSTEnabled, GSTInclusive: business.GSTInclusive,
				SubtotalPaise: computed.SubtotalPaise, TaxPaise: computed.TaxPaise,
				CGSTPaise: computed.CGSTPaise, SGSTPaise: computed.SGSTPaise, IGSTPaise: computed.IGSTPaise,
				RoundOffPaise: computed.RoundOffPaise, TotalPaise: computed.TotalPaise,
				AmountInWords:  billing.InWords(computed.TotalPaise),
				IdempotencyKey: fmt.Sprintf("demo-%s-%d", business.ID.Hex(), seq),
				CreatedBy:      business.ID, TurnID: "demo", IsDemo: true, IssuedAt: date, CreatedAt: date,
			}
			if customer.Phone != nil {
				inv.CustomerSnapshot.Phone = *customer.Phone
			}
			debit := &models.LedgerEntry{
				ID: primitive.NewObjectID(), EntryType: "debit", AmountPaise: computed.TotalPaise,
				Reason: "invoice", ReferenceKind: "invoice", ReferenceID: invoiceID, CreatedAt: date,
			}
			created, err := r.CreateInvoice(ctx, inv, movements, debit, "DM")
			if err != nil {
				return err
			}

			roll := rng.Intn(100)
			payAmount := int64(0)
			if roll < 62 {
				payAmount = created.ReceivablePaise
			} else if roll < 84 {
				payAmount = created.ReceivablePaise / 2
			}
			if payAmount <= 0 {
				continue
			}
			received := date.AddDate(0, 0, 1+rng.Intn(10))
			if received.After(now) {
				received = now
			}
			paymentID := primitive.NewObjectID()
			status := "partial"
			if payAmount >= created.ReceivablePaise {
				status = "paid"
			}
			payment := &models.Payment{
				ID: paymentID, BusinessID: business.ID, CustomerID: customer.ID,
				AmountPaise: payAmount, Mode: modes[rng.Intn(len(modes))],
				Allocations: []models.PaymentAllocation{{InvoiceID: created.ID, AmountPaise: payAmount}},
				ReceivedAt:  received, IdempotencyKey: fmt.Sprintf("demo-pay-%s-%d", business.ID.Hex(), seq),
				CreatedBy: business.ID, TurnID: "demo", IsDemo: true,
			}
			credit := models.LedgerEntry{
				ID: primitive.NewObjectID(), EntryType: "credit", AmountPaise: payAmount,
				Reason: "payment", ReferenceKind: "payment", ReferenceID: paymentID, CreatedAt: received,
			}
			if _, err := r.CreatePayment(ctx, payment,
				[]InvoicePaymentUpdate{{InvoiceID: created.ID, PaidPaise: payAmount, Status: status}},
				[]models.LedgerEntry{credit}); err != nil {
				return err
			}
		}
	}

	// A couple of plain-text notes give the customer timeline something real.
	for i, customer := range customers {
		if i >= 4 {
			break
		}
		body := []string{
			"Prefers delivery on Monday morning.",
			"Call before sending the monthly order.",
			"Usually pays by UPI at the end of the week.",
			"Asked for a separate bill for the shop account.",
		}[i]
		if _, err := r.CreateNote(ctx, &models.Note{
			ID: primitive.NewObjectID(), BusinessID: business.ID, CustomerID: customer.ID,
			Body: body, CreatedBy: business.ID, CreatedVia: "seed", IsDemo: true,
			CreatedAt: now.AddDate(0, -2, i), UpdatedAt: now.AddDate(0, -2, i),
		}); err != nil {
			return err
		}
	}
	return nil
}

func (r *Repo) PurgeDemo(ctx context.Context, businessID primitive.ObjectID) error {
	customers, err := r.db.Collection("customers").Find(ctx, bson.M{"business_id": businessID, "is_demo": true})
	if err != nil {
		return err
	}
	customerIDs := make([]primitive.ObjectID, 0, 16)
	for customers.Next(ctx) {
		var c models.Customer
		if err := customers.Decode(&c); err == nil {
			customerIDs = append(customerIDs, c.ID)
		}
	}
	_ = customers.Close(ctx)

	items, err := r.db.Collection("items").Find(ctx, bson.M{"business_id": businessID, "is_demo": true})
	if err != nil {
		return err
	}
	itemIDs := make([]primitive.ObjectID, 0, 32)
	for items.Next(ctx) {
		var it models.Item
		if err := items.Decode(&it); err == nil {
			itemIDs = append(itemIDs, it.ID)
		}
	}
	_ = items.Close(ctx)

	if len(customerIDs) > 0 {
		customerFilter := bson.M{"business_id": businessID, "customer_id": bson.M{"$in": customerIDs}}
		if _, err := r.db.Collection("payments").DeleteMany(ctx, customerFilter); err != nil {
			return err
		}
		if _, err := r.db.Collection("ledger_entries").DeleteMany(ctx, customerFilter); err != nil {
			return err
		}
		if _, err := r.db.Collection("notes").DeleteMany(ctx, customerFilter); err != nil {
			return err
		}
	}
	if _, err := r.db.Collection("invoices").DeleteMany(ctx, bson.M{"business_id": businessID, "is_demo": true}); err != nil {
		return err
	}
	if len(itemIDs) > 0 {
		if _, err := r.db.Collection("stock_movements").DeleteMany(ctx,
			bson.M{"business_id": businessID, "item_id": bson.M{"$in": itemIDs}}); err != nil {
			return err
		}
	}
	if _, err := r.db.Collection("items").DeleteMany(ctx, bson.M{"business_id": businessID, "is_demo": true}); err != nil {
		return err
	}
	if _, err := r.db.Collection("customers").DeleteMany(ctx, bson.M{"business_id": businessID, "is_demo": true}); err != nil {
		return err
	}
	_, err = r.db.Collection("businesses").UpdateOne(ctx,
		bson.M{"_id": businessID},
		bson.M{"$unset": bson.M{"demo_seeded_at": ""}},
	)
	return err
}

func normalizeName(s string) string {
	out := make([]rune, 0, len(s))
	lastSpace := false
	for _, r := range s {
		if r == ' ' || r == '\t' {
			if !lastSpace && len(out) > 0 {
				out = append(out, ' ')
			}
			lastSpace = true
			continue
		}
		lastSpace = false
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		out = append(out, r)
	}
	for len(out) > 0 && out[len(out)-1] == ' ' {
		out = out[:len(out)-1]
	}
	return string(out)
}
