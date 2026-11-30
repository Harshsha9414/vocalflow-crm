package httpapi

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/bson/primitive"

	"vocalflow/api/internal/models"
	"vocalflow/api/internal/nlu"
	"vocalflow/api/internal/repo"
)

type paymentAllocationPreview struct {
	InvoiceID   string `json:"invoice_id"`
	Number      string `json:"number"`
	AmountPaise int64  `json:"amount_paise"`
	paidBefore  int64
	receivable  int64
}

type paymentProposal struct {
	CustomerID      string                     `json:"customer_id"`
	CustomerName    string                     `json:"customer_name"`
	AmountPaise     int64                      `json:"amount_paise"`
	Mode            string                     `json:"mode"`
	Allocations     []paymentAllocationPreview `json:"allocations"`
	AdvancePaise    int64                      `json:"advance_paise"`
	UninvoicedPaise int64                      `json:"uninvoiced_paise"`
	BalanceBefore   int64                      `json:"balance_before"`
	BalanceAfter    int64                      `json:"balance_after"`
	IdempotencyKey  string                     `json:"-"`
}

func (vc *voiceConn) proposePayment(ctx context.Context, d nlu.PaymentDraft, source string) {
	if d.CustomerName == "" {
		_ = vc.send(map[string]any{
			"type":        "clarify",
			"question_hi": "किसका पैसा मिला? ग्राहक का नाम बोलिए।",
			"question_en": "Whose payment is it? Say the customer's name.",
			"options":     []any{},
		})
		return
	}

	customer, candidates, err := vc.matchCustomer(ctx, d.CustomerName)
	if err != nil {
		vc.h.log.Error("match customer", "err", err)
		vc.fail("INTERNAL", "ग्राहक नहीं ढूँढ पाए।", "Could not look up the customer.", true)
		return
	}
	if customer == nil {
		if len(candidates) > 1 {
			names := make([]string, 0, 2)
			for i := 0; i < len(candidates) && i < 2; i++ {
				names = append(names, candidates[i].Name)
			}
			vc.fail("CUSTOMER_AMBIGUOUS",
				"कौन से "+d.CustomerName+"? "+names[0]+", या "+names[1]+"?",
				"Which customer? "+names[0]+" or "+names[1]+"?", true)
			return
		}
		vc.fail("CUSTOMER_NOT_FOUND",
			d.CustomerName+" नाम का ग्राहक नहीं मिला।",
			"No customer named "+d.CustomerName+".", true)
		return
	}

	invoices, err := vc.h.repo.OutstandingInvoices(ctx, vc.business.ID, customer.ID)
	if err != nil {
		vc.h.log.Error("outstanding invoices", "err", err)
		vc.fail("INTERNAL", "बाकी बिल नहीं पढ़ पाए।", "Could not read the outstanding bills.", true)
		return
	}

	var due int64
	for _, inv := range invoices {
		d := inv.ReceivablePaise - inv.PaidPaise
		if d > 0 {
			due += d
		}
	}

	amount := d.AmountPaise
	if d.FullBalance || amount == 0 {
		if due > 0 {
			amount = due
		} else if customer.BalancePaise > 0 {
			amount = customer.BalancePaise
		}
	}

	if amount <= 0 {
		_ = vc.send(map[string]any{
			"type":        "clarify",
			"question_hi": "कितने रुपये मिले? जैसे “राकेश ने दस हज़ार जमा किए”।",
			"question_en": "How much was received? For example \"Rakesh paid ten thousand\".",
			"options":     []any{},
		})
		return
	}

	remaining := amount
	previews := make([]paymentAllocationPreview, 0, len(invoices))
	for _, inv := range invoices {
		if remaining <= 0 {
			break
		}
		lineDue := inv.ReceivablePaise - inv.PaidPaise
		if lineDue <= 0 {
			continue
		}
		alloc := remaining
		if alloc > lineDue {
			alloc = lineDue
		}
		previews = append(previews, paymentAllocationPreview{
			InvoiceID:   inv.ID.Hex(),
			Number:      inv.Number,
			AmountPaise: alloc,
			paidBefore:  inv.PaidPaise,
			receivable:  inv.ReceivablePaise,
		})
		remaining -= alloc
	}

	allocated := int64(0)
	for _, p := range previews {
		allocated += p.AmountPaise
	}
	balanceAfter := customer.BalancePaise - amount

	// Only a negative resulting balance is an advance. Anything else that was
	// not allocated to an invoice settles an uninvoiced debit (an opening
	// balance), and must not be labelled "advance".
	advance := int64(0)
	if balanceAfter < 0 {
		advance = -balanceAfter
	}
	uninvoiced := amount - allocated - advance
	if uninvoiced < 0 {
		uninvoiced = 0
	}

	pp := &paymentProposal{
		CustomerID:      customer.ID.Hex(),
		CustomerName:    customer.Name,
		AmountPaise:     amount,
		Mode:            d.Mode,
		Allocations:     previews,
		AdvancePaise:    advance,
		UninvoicedPaise: uninvoiced,
		BalanceBefore:   customer.BalancePaise,
		BalanceAfter:    balanceAfter,
		IdempotencyKey:  randomID(),
	}

	prop := proposal{
		ID:        randomID(),
		Intent:    "payment.record",
		Payment:   pp,
		Source:    source,
		CreatedAt: time.Now().UTC(),
	}
	if err := vc.storeProposal(ctx, prop); err != nil {
		vc.h.log.Error("store payment proposal", "err", err)
		vc.fail("INTERNAL", "भुगतान तैयार नहीं हो पाया।", "Could not prepare the payment.", true)
		return
	}
	vc.sendProposal(prop)
}

func (vc *voiceConn) commitPayment(ctx context.Context, pp paymentProposal) (*models.Payment, error) {
	customerID, err := primitive.ObjectIDFromHex(pp.CustomerID)
	if err != nil {
		return nil, errInvoiceCustomer
	}

	now := time.Now().UTC()
	payID := primitive.NewObjectID()

	allocations := make([]models.PaymentAllocation, 0, len(pp.Allocations))
	updates := make([]repo.InvoicePaymentUpdate, 0, len(pp.Allocations))
	credits := make([]models.LedgerEntry, 0, len(pp.Allocations)+1)

	for _, a := range pp.Allocations {
		invID, err := primitive.ObjectIDFromHex(a.InvoiceID)
		if err != nil {
			return nil, errInvoiceCustomer
		}
		allocations = append(allocations, models.PaymentAllocation{
			InvoiceID: invID, AmountPaise: a.AmountPaise,
		})

		newPaid := a.paidBefore + a.AmountPaise
		status := "partial"
		if newPaid >= a.receivable {
			status = "paid"
		}
		updates = append(updates, repo.InvoicePaymentUpdate{
			InvoiceID: invID, PaidPaise: newPaid, Status: status,
		})

		credits = append(credits, models.LedgerEntry{
			ID: primitive.NewObjectID(), EntryType: "credit",
			AmountPaise: a.AmountPaise, Reason: "payment",
			ReferenceKind: "invoice", ReferenceID: invID,
		})
	}

	if pp.UninvoicedPaise > 0 {
		credits = append(credits, models.LedgerEntry{
			ID: primitive.NewObjectID(), EntryType: "credit",
			AmountPaise: pp.UninvoicedPaise, Reason: "payment",
		})
	}
	if pp.AdvancePaise > 0 {
		credits = append(credits, models.LedgerEntry{
			ID: primitive.NewObjectID(), EntryType: "credit",
			AmountPaise: pp.AdvancePaise, Reason: "advance",
		})
	}

	pay := &models.Payment{
		ID: payID, BusinessID: vc.business.ID, CustomerID: customerID,
		AmountPaise: pp.AmountPaise, Mode: pp.Mode,
		Allocations: allocations, UnallocatedPaise: pp.AdvancePaise,
		ReceivedAt: now, IdempotencyKey: pp.IdempotencyKey,
		CreatedBy: vc.user.ID, TurnID: vc.turnID, CreatedAt: now,
	}

	return vc.h.repo.CreatePayment(ctx, pay, updates, credits)
}

func (vc *voiceConn) answerBalance(ctx context.Context, q nlu.LedgerQuery) {
	vc.resetFailure(ctx)
	if q.CustomerName == "" {
		_ = vc.send(map[string]any{
			"type":        "clarify",
			"question_hi": "किसका हिसाब देखना है? ग्राहक का नाम बोलिए।",
			"question_en": "Whose balance? Say the customer's name.",
			"options":     []any{},
		})
		return
	}

	customer, candidates, err := vc.matchCustomer(ctx, q.CustomerName)
	if err != nil || customer == nil {
		if len(candidates) > 1 {
			vc.fail("CUSTOMER_AMBIGUOUS", "कौन से "+q.CustomerName+"?", "Which customer?", true)
			return
		}
		vc.fail("CUSTOMER_NOT_FOUND",
			q.CustomerName+" नाम का ग्राहक नहीं मिला।",
			"No customer named "+q.CustomerName+".", true)
		return
	}

	balance := customer.BalancePaise
	advance := int64(0)
	if balance < 0 {
		advance = -balance
		balance = 0
	}

	speech := fmt.Sprintf("%s का बाकी %s है।", customer.Name, formatINR(balance))
	if balance == 0 && advance > 0 {
		speech = fmt.Sprintf("%s का कुछ बाकी नहीं। %s एडवांस जमा है।", customer.Name, formatINR(advance))
	} else if balance == 0 {
		speech = fmt.Sprintf("%s का कुछ बाकी नहीं है।", customer.Name)
	}

	_ = vc.send(map[string]any{
		"type": "answer", "kind": "balance",
		"customer":      map[string]any{"id": customer.ID.Hex(), "name": customer.Name},
		"balance_paise": balance, "advance_paise": advance,
		"speech_hi": speech,
		"speech_en": fmt.Sprintf("%s owes %s.", customer.Name, formatINR(balance)),
	})
}
