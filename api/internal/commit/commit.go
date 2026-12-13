// Package commit is the only component that writes financial records. It is
// deliberately separate from the tool registry: a model that can call tools has
// no path to this package.
package commit

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"

	"vocalflow/api/internal/billing"
	"vocalflow/api/internal/brain"
	"vocalflow/api/internal/models"
	"vocalflow/api/internal/payments"
	"vocalflow/api/internal/repo"
	"vocalflow/api/internal/validate"
)

// Config is the fallback billing context. In production the business record is
// loaded per request, because tenant identity must come from the authenticated
// session rather than from a model argument or a process-wide default.
type Config struct {
	GSTEnabled    bool
	GSTInclusive  bool
	IntraState    bool
	PlaceOfSupply string
	Prefix        string
	TurnID        string
}

type Committer struct {
	repo *repo.Repo
	cfg  Config
}

func New(r *repo.Repo, cfg Config) *Committer { return &Committer{repo: r, cfg: cfg} }

// Commit resolves the customer, builds the invoice from verified lines, and
// writes it inside the repository's transaction.
func (c *Committer) Commit(ctx context.Context, req brain.CommitRequest) (brain.CommitResult, error) {
	created, err := c.createInvoice(ctx, req)
	if err != nil {
		return brain.CommitResult{}, err
	}
	return brain.CommitResult{InvoiceID: created.ID.Hex(), Number: created.Number, TotalPaise: created.TotalPaise}, nil
}

// createInvoice resolves the customer, builds the invoice from verified lines and
// writes it. It is shared by the bill-only path and the composite.
func (c *Committer) createInvoice(ctx context.Context, req brain.CommitRequest) (*models.Invoice, error) {
	businessID, err := primitive.ObjectIDFromHex(req.BusinessID)
	if err != nil {
		return nil, fmt.Errorf("commit: business id: %w", err)
	}
	userID, err := primitive.ObjectIDFromHex(req.UserID)
	if err != nil {
		return nil, fmt.Errorf("commit: user id: %w", err)
	}

	cfg := c.cfg
	cfg.TurnID = req.SessionID
	sellerState := ""
	if biz, err := c.repo.BusinessByID(ctx, businessID); err == nil {
		cfg.GSTEnabled = biz.GSTEnabled
		cfg.GSTInclusive = biz.GSTInclusive
		sellerState = strings.TrimSpace(biz.StateCode)
		cfg.PlaceOfSupply = sellerState
		if biz.InvoicePrefix != "" {
			cfg.Prefix = biz.InvoicePrefix
		}
	}

	customerID, err := primitive.ObjectIDFromHex(req.CustomerID)
	if err != nil {
		if !req.Walkin {
			return nil, fmt.Errorf("commit: customer id: %w", err)
		}
		w, err := c.repo.WalkinCustomer(ctx, businessID)
		if err != nil {
			return nil, fmt.Errorf("commit: walk-in customer: %w", err)
		}
		customerID = w.ID
	}

	snapshot := models.CustomerSnapshot{Name: req.CustomerName}
	cust, err := c.repo.CustomerByID(ctx, businessID, customerID)
	if err != nil {
		if !req.Walkin {
			return nil, fmt.Errorf("commit: customer: %w", err)
		}
	} else {
		snapshot.Name = cust.Name
		if cust.Phone != nil {
			snapshot.Phone = *cust.Phone
		}
		snapshot.GSTIN = cust.GSTIN
		snapshot.StateCode = cust.Address.StateCode
	}

	if snapshot.StateCode != "" {
		cfg.PlaceOfSupply = snapshot.StateCode
	}
	cfg.IntraState = sameState(sellerState, snapshot.StateCode)

	key := strings.TrimSpace(req.IdempotencyKey)
	if key == "" {
		key = newKey()
	}
	inv, movements, debit, err := Build(req, snapshot, cfg, key)
	if err != nil {
		return nil, err
	}
	inv.CustomerID = customerID
	inv.BusinessID = businessID
	inv.CreatedBy = userID

	return c.repo.CreateInvoice(ctx, inv, movements, debit, cfg.Prefix)
}

// CommitBillWithPayment creates the bill and then applies the receipt to it.
//
// A single MongoDB transaction cannot span CreateInvoice and CreatePayment
// without new repository code, so the composite compensates instead: if the
// payment fails, the invoice is voided immediately, which reverses its stock and
// ledger entries. The store therefore never sees a bill that was paid for and
// lost its payment.
func (c *Committer) CommitBillWithPayment(ctx context.Context, req brain.BillPaymentRequest) (brain.BillPaymentResult, error) {
	businessID, err := primitive.ObjectIDFromHex(req.BusinessID)
	if err != nil {
		return brain.BillPaymentResult{}, fmt.Errorf("commit: business id: %w", err)
	}
	userID, err := primitive.ObjectIDFromHex(req.UserID)
	if err != nil {
		return brain.BillPaymentResult{}, fmt.Errorf("commit: user id: %w", err)
	}

	inv, err := c.createInvoice(ctx, req.CommitRequest)
	if err != nil {
		return brain.BillPaymentResult{}, err
	}

	// The invoice is written, so a fresh read of the customer and their open
	// bills includes it. FIFO then runs oldest-first and reaches the new bill
	// last, which is exactly the rule the product promises.
	customer, err := c.repo.CustomerByID(ctx, businessID, inv.CustomerID)
	if err != nil {
		c.compensate(ctx, businessID, inv, userID)
		return brain.BillPaymentResult{}, err
	}
	open, err := c.repo.OutstandingInvoices(ctx, businessID, inv.CustomerID)
	if err != nil {
		c.compensate(ctx, businessID, inv, userID)
		return brain.BillPaymentResult{}, err
	}

	invoices := make([]payments.Invoice, 0, len(open))
	for _, o := range open {
		invoices = append(invoices, payments.Invoice{
			ID: o.ID.Hex(), Number: o.Number,
			Receivable: o.ReceivablePaise, Paid: o.PaidPaise,
			IssuedAt: o.IssuedAt, Status: o.Status,
		})
	}
	plan := payments.Allocate(req.PayAmountPaise, customer.BalancePaise, invoices)

	preq := brain.PaymentRequest{
		BusinessID: req.BusinessID, UserID: req.UserID, SessionID: req.SessionID,
		CustomerID: inv.CustomerID.Hex(), CustomerName: inv.CustomerSnapshot.Name,
		Mode: req.PayMode, AmountPaise: req.PayAmountPaise,
		AdvancePaise: plan.Advance, UninvoicedPaise: plan.Uninvoiced,
		IdempotencyKey: req.PayKey,
	}
	for _, a := range plan.Allocations {
		preq.Allocations = append(preq.Allocations, brain.PaymentAllocation{
			InvoiceID: a.InvoiceID, AmountPaise: a.AmountPaise,
			PaidBefore: a.PaidBefore, Receivable: a.Receivable,
		})
	}

	if _, err := c.RecordPayment(ctx, preq); err != nil {
		if cerr := c.compensate(ctx, businessID, inv, userID); cerr != nil {
			// The bill exists and could not be reversed. Never report this as a
			// plain failure: the owner has to know the bill is on the books.
			return brain.BillPaymentResult{}, fmt.Errorf("%w (payment: %v, reversal: %v)", brain.ErrBillWithoutPayment, err, cerr)
		}
		return brain.BillPaymentResult{}, err
	}

	return brain.BillPaymentResult{
		InvoiceID: inv.ID.Hex(), Number: inv.Number,
		TotalPaise: inv.TotalPaise, PaidPaise: plan.Allocated,
		AdvancePaise: plan.Advance,
	}, nil
}

// compensate undoes the invoice when the payment half of a composite fails.
// compensate undoes the invoice when the payment half of a composite fails, and
// reports whether the reversal actually succeeded. A silent failure here would
// leave a bill on the books that the owner believes was rejected.
func (c *Committer) compensate(ctx context.Context, businessID primitive.ObjectID, inv *models.Invoice, userID primitive.ObjectID) error {
	_, err := c.repo.VoidInvoice(ctx, businessID, inv.ID, "composite payment failed", userID)
	return err
}

// VoidBill reverses a saved bill through the repository, which writes the
// reversing stock, ledger and balance entries. Nothing is deleted.
func (c *Committer) VoidBill(ctx context.Context, req brain.VoidRequest) (brain.CommitResult, error) {
	businessID, err := primitive.ObjectIDFromHex(req.BusinessID)
	if err != nil {
		return brain.CommitResult{}, fmt.Errorf("commit: business id: %w", err)
	}
	userID, err := primitive.ObjectIDFromHex(req.UserID)
	if err != nil {
		return brain.CommitResult{}, fmt.Errorf("commit: user id: %w", err)
	}
	invoiceID, err := primitive.ObjectIDFromHex(req.InvoiceID)
	if err != nil {
		return brain.CommitResult{}, fmt.Errorf("commit: invoice id: %w", err)
	}

	reason := req.Reason
	if strings.TrimSpace(reason) == "" {
		reason = "voided by voice"
	}

	inv, err := c.repo.VoidInvoice(ctx, businessID, invoiceID, reason, userID)
	if err != nil {
		return brain.CommitResult{}, err
	}
	return brain.CommitResult{InvoiceID: inv.ID.Hex(), Number: inv.Number, TotalPaise: inv.TotalPaise}, nil
}

// VoidPayment reverses a receipt through the repository, which restores the
// affected invoices and writes the reversing ledger entry.
func (c *Committer) VoidPayment(ctx context.Context, req brain.VoidPaymentRequest) (brain.VoidPaymentResult, error) {
	businessID, err := primitive.ObjectIDFromHex(req.BusinessID)
	if err != nil {
		return brain.VoidPaymentResult{}, fmt.Errorf("commit: business id: %w", err)
	}
	userID, err := primitive.ObjectIDFromHex(req.UserID)
	if err != nil {
		return brain.VoidPaymentResult{}, fmt.Errorf("commit: user id: %w", err)
	}
	paymentID, err := primitive.ObjectIDFromHex(req.PaymentID)
	if err != nil {
		return brain.VoidPaymentResult{}, fmt.Errorf("commit: payment id: %w", err)
	}

	pay, err := c.repo.VoidPayment(ctx, businessID, paymentID, userID)
	if err != nil {
		return brain.VoidPaymentResult{}, err
	}
	return brain.VoidPaymentResult{PaymentID: pay.ID.Hex(), AmountPaise: pay.AmountPaise}, nil
}

// Build is pure: it turns verified lines into the exact records to write. Money
// is computed only by billing.Compute, and every field is derived, never taken
// from a model.
func Build(req brain.CommitRequest, snapshot models.CustomerSnapshot, cfg Config, key string) (*models.Invoice, []models.StockMovement, *models.LedgerEntry, error) {
	if len(req.Lines) == 0 {
		return nil, nil, nil, fmt.Errorf("commit: no lines")
	}

	inputs := make([]billing.LineInput, 0, len(req.Lines))
	for _, l := range req.Lines {
		unit := l.Unit
		if unit == "" {
			return nil, nil, nil, fmt.Errorf("commit: line %q has no unit", l.ItemName)
		}
		inputs = append(inputs, billing.LineInput{
			ItemID:      l.ItemID,
			Name:        l.ItemName,
			Qty:         l.Qty,
			Unit:        unit,
			AmountMode:  l.Mode,
			RatePaise:   l.RatePaise,
			AmountPaise: l.TotalPaise,
			GSTRateBP:   l.GSTRateBP,
		})
	}

	res, err := billing.Compute(inputs, cfg.GSTEnabled, cfg.GSTInclusive, cfg.IntraState)
	if err != nil {
		return nil, nil, nil, err
	}

	now := time.Now().UTC()
	invID := primitive.NewObjectID()

	lines := make([]models.InvoiceLine, 0, len(res.Lines))
	movements := make([]models.StockMovement, 0, len(res.Lines))
	for _, l := range res.Lines {
		var itemID primitive.ObjectID
		if l.ItemID != "" {
			itemID, _ = primitive.ObjectIDFromHex(l.ItemID)
		}
		lines = append(lines, models.InvoiceLine{
			ItemID: itemID, Name: l.Name, Qty: l.Qty, Unit: l.Unit,
			AmountMode: l.AmountMode, RatePaise: l.RatePaise,
			LineAmountPaise: l.LineAmountPaise, RateIsDerived: l.RateIsDerived,
			GSTRateBP: l.GSTRateBP, TaxablePaise: l.TaxablePaise,
			CGSTPaise: l.CGSTPaise, SGSTPaise: l.SGSTPaise, IGSTPaise: l.IGSTPaise,
			LineTotalPaise: l.LineTotalPaise,
		})
		if !itemID.IsZero() {
			movements = append(movements, models.StockMovement{
				ID: primitive.NewObjectID(), ItemID: itemID, Type: "sale",
				QtyDelta: -l.Qty, Unit: l.Unit,
				UnitPricePaise: l.RatePaise, TotalPaise: l.LineTotalPaise,
				TurnID: cfg.TurnID,
			})
		}
	}

	inv := &models.Invoice{
		ID: invID,
		FY: billing.FinancialYear(now), IsWalkin: req.Walkin,
		CustomerSnapshot: snapshot, Lines: lines,
		GSTEnabled: cfg.GSTEnabled, GSTInclusive: cfg.GSTInclusive, PlaceOfSupply: cfg.PlaceOfSupply,
		SubtotalPaise: res.SubtotalPaise, TaxPaise: res.TaxPaise,
		CGSTPaise: res.CGSTPaise, SGSTPaise: res.SGSTPaise, IGSTPaise: res.IGSTPaise,
		RoundOffPaise: res.RoundOffPaise, TotalPaise: res.TotalPaise,
		ReceivablePaise: res.TotalPaise,
		AmountInWords:   billing.InWords(res.TotalPaise),
		Status:          "unpaid",
		IdempotencyKey:  key,
		TurnID:          cfg.TurnID,
		IssuedAt:        now, CreatedAt: now,
	}

	debit := &models.LedgerEntry{
		ID: primitive.NewObjectID(), EntryType: "debit",
		AmountPaise: res.TotalPaise, Reason: "invoice",
		ReferenceKind: "invoice", ReferenceID: invID,
	}

	return inv, movements, debit, nil
}

// sameState decides the GST split. A missing buyer state means a local/walk-in
// sale and stays intra-state; a missing seller state cannot prove inter-state,
// so it also defaults to intra-state rather than charging IGST by accident.
func sameState(seller, buyer string) bool {
	seller = strings.TrimSpace(seller)
	buyer = strings.TrimSpace(buyer)
	if seller == "" || buyer == "" {
		return true
	}
	return seller == buyer
}

func newKey() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("voice-%d", time.Now().UnixNano())
	}
	return "voice-" + hex.EncodeToString(b[:])
}

// RecordPayment writes a receipt and its allocation in one transaction. The
// allocation plan was frozen in the draft and verified before the gate, so this
// function only maps it onto the repository's existing payment path.
func (c *Committer) RecordPayment(ctx context.Context, req brain.PaymentRequest) (brain.PaymentResult, error) {
	businessID, err := primitive.ObjectIDFromHex(req.BusinessID)
	if err != nil {
		return brain.PaymentResult{}, fmt.Errorf("commit: business id: %w", err)
	}
	userID, err := primitive.ObjectIDFromHex(req.UserID)
	if err != nil {
		return brain.PaymentResult{}, fmt.Errorf("commit: user id: %w", err)
	}
	customerID, err := primitive.ObjectIDFromHex(req.CustomerID)
	if err != nil {
		return brain.PaymentResult{}, fmt.Errorf("commit: customer id: %w", err)
	}

	now := time.Now().UTC()
	payID := primitive.NewObjectID()

	allocations := make([]models.PaymentAllocation, 0, len(req.Allocations))
	updates := make([]repo.InvoicePaymentUpdate, 0, len(req.Allocations))
	credits := make([]models.LedgerEntry, 0, len(req.Allocations)+2)

	for _, a := range req.Allocations {
		invID, err := primitive.ObjectIDFromHex(a.InvoiceID)
		if err != nil {
			return brain.PaymentResult{}, fmt.Errorf("commit: invoice id: %w", err)
		}
		allocations = append(allocations, models.PaymentAllocation{InvoiceID: invID, AmountPaise: a.AmountPaise})
		updates = append(updates, repo.InvoicePaymentUpdate{
			InvoiceID: invID,
			PaidPaise: a.PaidBefore + a.AmountPaise,
			Status:    payments.StatusAfter(a.PaidBefore+a.AmountPaise, a.Receivable),
		})
		credits = append(credits, models.LedgerEntry{
			ID: primitive.NewObjectID(), EntryType: "credit",
			AmountPaise: a.AmountPaise, Reason: "payment",
			ReferenceKind: "invoice", ReferenceID: invID,
		})
	}

	if req.UninvoicedPaise > 0 {
		credits = append(credits, models.LedgerEntry{
			ID: primitive.NewObjectID(), EntryType: "credit",
			AmountPaise: req.UninvoicedPaise, Reason: "payment",
		})
	}
	if req.AdvancePaise > 0 {
		credits = append(credits, models.LedgerEntry{
			ID: primitive.NewObjectID(), EntryType: "credit",
			AmountPaise: req.AdvancePaise, Reason: "advance",
		})
	}

	mode := req.Mode
	if mode == "" {
		mode = "cash"
	}
	key := req.IdempotencyKey
	if key == "" {
		key = newKey()
	}

	pay := &models.Payment{
		ID: payID, BusinessID: businessID, CustomerID: customerID,
		AmountPaise: req.AmountPaise, Mode: mode,
		Allocations: allocations, UnallocatedPaise: req.AdvancePaise,
		ReceivedAt: now, IdempotencyKey: key,
		CreatedBy: userID, TurnID: req.SessionID, CreatedAt: now,
	}

	created, err := c.repo.CreatePayment(ctx, pay, updates, credits)
	if err != nil {
		return brain.PaymentResult{}, err
	}
	return brain.PaymentResult{PaymentID: created.ID.Hex(), AllocatedPaise: req.AmountPaise - req.AdvancePaise, AdvancePaise: req.AdvancePaise}, nil
}

// DeleteCustomer removes a customer only when nothing has been recorded against
// them. The repository's delete has no guard of its own, so the history check is
// explicit here.
func (c *Committer) DeleteCustomer(ctx context.Context, req brain.DeleteRequest) error {
	businessID, err := primitive.ObjectIDFromHex(req.BusinessID)
	if err != nil {
		return fmt.Errorf("commit: business id: %w", err)
	}
	customerID, err := primitive.ObjectIDFromHex(req.TargetID)
	if err != nil {
		return fmt.Errorf("commit: customer id: %w", err)
	}
	userID, err := primitive.ObjectIDFromHex(req.UserID)
	if err != nil {
		return fmt.Errorf("commit: user id: %w", err)
	}

	invoices, payments, ledger, err := c.repo.CustomerHistory(ctx, businessID, customerID)
	if err != nil {
		return err
	}
	if invoices+payments+ledger > 0 {
		return brain.ErrCustomerHasHistory
	}
	if err := c.repo.DeleteCustomer(ctx, businessID, customerID, userID); err != nil {
		if errors.Is(err, repo.ErrCustomerHasHistory) {
			return brain.ErrCustomerHasHistory
		}
		return err
	}
	return nil
}

// DeleteItem delegates to the repository, which refuses an item with bills or
// sales; the sentinel is translated so the owner hears why.
func (c *Committer) DeleteItem(ctx context.Context, req brain.DeleteRequest) error {
	businessID, err := primitive.ObjectIDFromHex(req.BusinessID)
	if err != nil {
		return fmt.Errorf("commit: business id: %w", err)
	}
	itemID, err := primitive.ObjectIDFromHex(req.TargetID)
	if err != nil {
		return fmt.Errorf("commit: item id: %w", err)
	}
	userID, err := primitive.ObjectIDFromHex(req.UserID)
	if err != nil {
		return fmt.Errorf("commit: user id: %w", err)
	}
	if err := c.repo.DeleteItem(ctx, businessID, itemID, userID); err != nil {
		if errors.Is(err, repo.ErrItemHasHistory) {
			return brain.ErrItemHasHistory
		}
		return err
	}
	return nil
}

// AddStock writes one stock movement. The quantity was verified against the
// owner's words before the gate, so this only maps it onto the repository.
func (c *Committer) AddStock(ctx context.Context, req brain.StockRequest) (brain.StockResult, error) {
	businessID, err := primitive.ObjectIDFromHex(req.BusinessID)
	if err != nil {
		return brain.StockResult{}, fmt.Errorf("commit: business id: %w", err)
	}
	userID, err := primitive.ObjectIDFromHex(req.UserID)
	if err != nil {
		return brain.StockResult{}, fmt.Errorf("commit: user id: %w", err)
	}
	if req.Qty <= 0 {
		return brain.StockResult{}, fmt.Errorf("commit: stock quantity must be positive")
	}

	mvType := "purchase"
	if req.Opening {
		mvType = "opening"
	}
	mv := &models.StockMovement{
		ID:        primitive.NewObjectID(),
		Type:      mvType,
		QtyDelta:  req.Qty,
		Unit:      req.Unit,
		CreatedBy: userID,
		TurnID:    req.SessionID,
		CreatedAt: time.Now().UTC(),
	}
	if req.RatePaise > 0 {
		mv.UnitPricePaise = req.RatePaise
		mv.TotalPaise = int64(req.Qty*float64(req.RatePaise) + 0.5)
	}

	// No item id means the owner brought in a product the catalogue does not
	// have yet. Create the item and its first movement together.
	if strings.TrimSpace(req.ItemID) == "" {
		name := strings.TrimSpace(req.ItemName)
		if name == "" {
			return brain.StockResult{}, fmt.Errorf("commit: new item name is required")
		}
		unit := strings.TrimSpace(req.Unit)
		if unit == "" {
			unit = "piece"
		}
		unitKind := "count"
		switch strings.ToLower(unit) {
		case "kg", "g", "gram", "quintal":
			unitKind = "weight"
		case "litre", "liter", "l", "ml":
			unitKind = "volume"
		}
		now := time.Now().UTC()
		item := &models.Item{
			ID:             primitive.NewObjectID(),
			BusinessID:     businessID,
			Name:           name,
			Unit:           unit,
			UnitKind:       unitKind,
			QtyOnHand:      req.Qty,
			CostPricePaise: req.RatePaise,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		mv.Unit = unit
		mv.QtyBefore = 0
		mv.QtyAfter = req.Qty
		if err := c.repo.CreateItemWithMovement(ctx, item, mv); err != nil {
			return brain.StockResult{}, err
		}
		return brain.StockResult{ItemName: item.Name, QtyAfter: item.QtyOnHand, NewItem: true}, nil
	}

	itemID, err := primitive.ObjectIDFromHex(req.ItemID)
	if err != nil {
		return brain.StockResult{}, fmt.Errorf("commit: item id: %w", err)
	}
	item, err := c.repo.ApplyMovement(ctx, businessID, itemID, req.Qty, mv)
	if err != nil {
		return brain.StockResult{}, err
	}
	return brain.StockResult{ItemName: item.Name, QtyAfter: item.QtyOnHand}, nil
}

// UpdateCustomer applies a partial correction and writes its audit event with
// the change. Nil fields mean unchanged; an empty string clears a field where
// the field rules allow it.
func (c *Committer) UpdateCustomer(ctx context.Context, req brain.CustomerUpdateRequest) (brain.CustomerResult, error) {
	businessID, err := primitive.ObjectIDFromHex(req.BusinessID)
	if err != nil {
		return brain.CustomerResult{}, fmt.Errorf("commit: business id: %w", err)
	}
	customerID, err := primitive.ObjectIDFromHex(req.CustomerID)
	if err != nil {
		return brain.CustomerResult{}, fmt.Errorf("commit: customer id: %w", err)
	}
	userID, err := primitive.ObjectIDFromHex(req.UserID)
	if err != nil {
		return brain.CustomerResult{}, fmt.Errorf("commit: user id: %w", err)
	}

	set := bson.M{"updated_at": time.Now().UTC()}
	changed := false
	if req.Name != nil {
		name, err := validate.Name(*req.Name)
		if err != nil {
			return brain.CustomerResult{}, fmt.Errorf("commit: %w", err)
		}
		set["name"] = name
		set["name_normalized"] = validate.NormalizeName(name)
		changed = true
	}
	if req.Phone != nil {
		phone, err := validate.Phone(*req.Phone)
		if err != nil {
			return brain.CustomerResult{}, fmt.Errorf("commit: %w", err)
		}
		set["phone"] = phone
		changed = true
	}
	if req.Address != nil {
		set["address.line1"] = strings.TrimSpace(*req.Address)
		changed = true
	}
	if req.GSTIN != nil {
		gstin, err := validate.GSTIN(*req.GSTIN)
		if err != nil {
			return brain.CustomerResult{}, fmt.Errorf("commit: %w", err)
		}
		set["gstin"] = gstin
		changed = true
	}
	if req.StateCode != nil {
		code, err := validate.StateCode(*req.StateCode)
		if err != nil {
			return brain.CustomerResult{}, fmt.Errorf("commit: %w", err)
		}
		set["state_code"] = code
		changed = true
	}
	if !changed {
		return brain.CustomerResult{}, fmt.Errorf("commit: no customer fields to update")
	}

	updated, err := c.repo.UpdateCustomer(ctx, businessID, customerID, set, models.AuditEvent{
		BusinessID: businessID, UserID: userID, Action: "customer.update",
		TargetKind: "customer", TargetID: customerID, At: time.Now().UTC(),
	})
	if err != nil {
		return brain.CustomerResult{}, err
	}
	return brain.CustomerResult{ID: updated.ID.Hex(), Name: updated.Name}, nil
}

// UpdateItem applies a partial correction and writes its audit event with the
// change.
func (c *Committer) UpdateItem(ctx context.Context, req brain.ItemUpdateRequest) (brain.ItemResult, error) {
	businessID, err := primitive.ObjectIDFromHex(req.BusinessID)
	if err != nil {
		return brain.ItemResult{}, fmt.Errorf("commit: business id: %w", err)
	}
	itemID, err := primitive.ObjectIDFromHex(req.ItemID)
	if err != nil {
		return brain.ItemResult{}, fmt.Errorf("commit: item id: %w", err)
	}
	userID, err := primitive.ObjectIDFromHex(req.UserID)
	if err != nil {
		return brain.ItemResult{}, fmt.Errorf("commit: user id: %w", err)
	}

	set := bson.M{"updated_at": time.Now().UTC()}
	changed := false
	if req.Name != nil {
		name, err := validate.Name(*req.Name)
		if err != nil {
			return brain.ItemResult{}, fmt.Errorf("commit: %w", err)
		}
		set["name"] = name
		set["name_normalized"] = validate.NormalizeName(name)
		changed = true
	}
	if req.Unit != nil {
		unit := strings.TrimSpace(*req.Unit)
		if unit == "" {
			return brain.ItemResult{}, fmt.Errorf("commit: unit is required")
		}
		set["unit"] = unit
		changed = true
	}
	if req.SellPricePaise != nil {
		if *req.SellPricePaise < 0 {
			return brain.ItemResult{}, fmt.Errorf("commit: price cannot be negative")
		}
		set["sell_price_paise"] = *req.SellPricePaise
		changed = true
	}
	if req.CostPricePaise != nil {
		if *req.CostPricePaise < 0 {
			return brain.ItemResult{}, fmt.Errorf("commit: cost cannot be negative")
		}
		set["cost_price_paise"] = *req.CostPricePaise
		changed = true
	}
	if req.GSTRateBP != nil {
		if !billing.ValidRate(*req.GSTRateBP) {
			return brain.ItemResult{}, fmt.Errorf("commit: unsupported GST rate")
		}
		set["gst_rate_bp"] = *req.GSTRateBP
		changed = true
	}
	if req.LowStockThreshold != nil {
		if *req.LowStockThreshold < 0 {
			return brain.ItemResult{}, fmt.Errorf("commit: threshold cannot be negative")
		}
		set["low_stock_threshold"] = *req.LowStockThreshold
		changed = true
	}
	if len(req.Aliases) > 0 {
		aliases := make([]string, 0, len(req.Aliases))
		for _, a := range req.Aliases {
			if a = strings.TrimSpace(a); a != "" {
				aliases = append(aliases, a)
			}
		}
		if len(aliases) > 0 {
			set["aliases"] = aliases
			changed = true
		}
	}
	if !changed {
		return brain.ItemResult{}, fmt.Errorf("commit: no item fields to update")
	}

	updated, err := c.repo.UpdateItem(ctx, businessID, itemID, set, models.AuditEvent{
		BusinessID: businessID, UserID: userID, Action: "item.update",
		TargetKind: "item", TargetID: itemID, At: time.Now().UTC(),
	})
	if err != nil {
		return brain.ItemResult{}, err
	}
	return brain.ItemResult{ID: updated.ID.Hex(), Name: updated.Name}, nil
}

// CreateCustomer writes one customer. The name is whatever the owner said; the
// phone is normalised to digits, and a duplicate phone is refused by the
// repository's unique index rather than silently merged.
func (c *Committer) CreateCustomer(ctx context.Context, req brain.CustomerRequest) (brain.CustomerResult, error) {
	businessID, err := primitive.ObjectIDFromHex(req.BusinessID)
	if err != nil {
		return brain.CustomerResult{}, fmt.Errorf("commit: business id: %w", err)
	}
	if _, err := primitive.ObjectIDFromHex(req.UserID); err != nil {
		return brain.CustomerResult{}, fmt.Errorf("commit: user id: %w", err)
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return brain.CustomerResult{}, fmt.Errorf("commit: customer name is required")
	}

	now := time.Now().UTC()
	cust := &models.Customer{
		ID:             primitive.NewObjectID(),
		BusinessID:     businessID,
		Name:           name,
		NameNormalized: strings.ToLower(strings.Join(strings.Fields(name), " ")),
		CreatedVia:     "voice",
		CreatedAt:      now,
	}
	if phone := digitsOnly(req.Phone); phone != "" {
		cust.Phone = &phone
	}
	if addr := strings.TrimSpace(req.Address); addr != "" {
		cust.Address = models.Address{Line1: addr}
	}

	if err := c.repo.CreateCustomer(ctx, cust); err != nil {
		return brain.CustomerResult{}, err
	}
	return brain.CustomerResult{ID: cust.ID.Hex(), Name: cust.Name}, nil
}

func digitsOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// CreateNote writes one plain-text note. It has no financial consequence, which
// is why it is the only write that never opens a gate.
func (c *Committer) CreateNote(ctx context.Context, req brain.NoteRequest) error {
	businessID, err := primitive.ObjectIDFromHex(req.BusinessID)
	if err != nil {
		return fmt.Errorf("commit: business id: %w", err)
	}
	customerID, err := primitive.ObjectIDFromHex(req.CustomerID)
	if err != nil {
		return fmt.Errorf("commit: customer id: %w", err)
	}
	userID, err := primitive.ObjectIDFromHex(req.UserID)
	if err != nil {
		return fmt.Errorf("commit: user id: %w", err)
	}
	body := strings.TrimSpace(req.Body)
	if body == "" {
		return fmt.Errorf("commit: empty note")
	}

	_, err = c.repo.CreateNote(ctx, &models.Note{
		ID:         primitive.NewObjectID(),
		BusinessID: businessID,
		CustomerID: customerID,
		Body:       body,
		CreatedBy:  userID,
		CreatedVia: "voice",
		CreatedAt:  time.Now().UTC(),
	})
	return err
}
