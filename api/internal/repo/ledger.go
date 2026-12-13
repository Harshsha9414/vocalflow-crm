package repo

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"vocalflow/api/internal/models"
)

type InvoicePaymentUpdate struct {
	InvoiceID primitive.ObjectID
	PaidPaise int64
	Status    string
}

// Statement returns the append-only ledger in time order with a computed
// running balance. The stored running_balance_paise is a convenience column and
// is never trusted for arithmetic.
func (r *Repo) Statement(ctx context.Context, businessID, customerID primitive.ObjectID) ([]models.LedgerEntry, error) {
	cur, err := r.db.Collection("ledger_entries").Find(ctx,
		bson.M{"business_id": businessID, "customer_id": customerID},
		options.Find().SetSort(bson.D{{Key: "created_at", Value: 1}, {Key: "_id", Value: 1}}),
	)
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)

	out := make([]models.LedgerEntry, 0, 32)
	if err := cur.All(ctx, &out); err != nil {
		return nil, err
	}

	var running int64
	for i := range out {
		if out[i].EntryType == "debit" {
			running += out[i].AmountPaise
		} else {
			running -= out[i].AmountPaise
		}
		out[i].RunningBalancePaise = running
	}
	return out, nil
}

// OutstandingInvoices returns unpaid or partially paid invoices, oldest first,
// so allocation is FIFO.
func (r *Repo) OutstandingInvoices(ctx context.Context, businessID, customerID primitive.ObjectID) ([]models.Invoice, error) {
	cur, err := r.db.Collection("invoices").Find(ctx, bson.M{
		"business_id": businessID,
		"customer_id": customerID,
		"status":      bson.M{"$in": []string{"unpaid", "partial"}},
	}, options.Find().SetSort(bson.D{{Key: "issued_at", Value: 1}}))
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)

	out := make([]models.Invoice, 0, 8)
	if err := cur.All(ctx, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *Repo) PaymentByKey(ctx context.Context, businessID primitive.ObjectID, key string) (*models.Payment, error) {
	var p models.Payment
	err := r.db.Collection("payments").FindOne(ctx, bson.M{
		"business_id": businessID, "idempotency_key": key,
	}).Decode(&p)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// CreatePayment writes the payment, the invoice status changes, the ledger
// credits and the customer balance in one transaction. Overpayment is kept as a
// customer advance (a negative balance), never rejected.
func (r *Repo) CreatePayment(
	ctx context.Context,
	p *models.Payment,
	updates []InvoicePaymentUpdate,
	credits []models.LedgerEntry,
) (*models.Payment, error) {
	if p.IdempotencyKey != "" {
		if existing, err := r.PaymentByKey(ctx, p.BusinessID, p.IdempotencyKey); err == nil {
			return existing, nil
		}
	}

	sess, err := r.db.Client().StartSession()
	if err != nil {
		return nil, err
	}
	defer sess.EndSession(ctx)

	now := time.Now().UTC()

	_, err = sess.WithTransaction(ctx, func(sc mongo.SessionContext) (any, error) {
		if p.CreatedAt.IsZero() {
			p.CreatedAt = now
		}
		if _, err := r.db.Collection("payments").InsertOne(sc, p); err != nil {
			return nil, err
		}

		for _, u := range updates {
			if _, err := r.db.Collection("invoices").UpdateOne(sc,
				bson.M{"_id": u.InvoiceID, "business_id": p.BusinessID},
				bson.M{"$set": bson.M{"paid_paise": u.PaidPaise, "status": u.Status}},
			); err != nil {
				return nil, err
			}
		}

		for i := range credits {
			credits[i].BusinessID = p.BusinessID
			credits[i].CustomerID = p.CustomerID
			if credits[i].CreatedAt.IsZero() {
				credits[i].CreatedAt = now
			}
			if _, err := r.db.Collection("ledger_entries").InsertOne(sc, credits[i]); err != nil {
				return nil, err
			}
		}

		if _, err := r.db.Collection("customers").UpdateOne(sc,
			bson.M{"_id": p.CustomerID, "business_id": p.BusinessID},
			bson.M{"$inc": bson.M{"balance_paise": -p.AmountPaise}, "$set": bson.M{"updated_at": now}},
		); err != nil {
			return nil, err
		}

		if err := r.writeAudit(sc, models.AuditEvent{
			BusinessID: p.BusinessID, UserID: p.CreatedBy,
			Action: "payment.create", TargetKind: "payment", TargetID: p.ID,
			AmountPaise: p.AmountPaise, Summary: p.IdempotencyKey, TurnID: p.TurnID, At: now,
		}); err != nil {
			return nil, err
		}

		return nil, nil
	})
	if err != nil {
		if mongo.IsDuplicateKeyError(err) && p.IdempotencyKey != "" {
			if existing, e := r.PaymentByKey(ctx, p.BusinessID, p.IdempotencyKey); e == nil {
				return existing, nil
			}
		}
		return nil, err
	}
	return p, nil
}

// VoidPayment reverses a receipt: each allocated invoice gets its dues back,
// a debit entry offsets the original credit, and the customer balance rises
// again. Nothing is deleted; the payment is marked void so a second void of
// the same receipt is refused.
func (r *Repo) VoidPayment(ctx context.Context, businessID, paymentID, userID primitive.ObjectID) (*models.Payment, error) {
	var out *models.Payment
	now := time.Now().UTC()

	sess, err := r.db.Client().StartSession()
	if err != nil {
		return nil, err
	}
	defer sess.EndSession(ctx)

	_, err = sess.WithTransaction(ctx, func(sc mongo.SessionContext) (any, error) {
		var p models.Payment
		if err := r.db.Collection("payments").FindOne(sc,
			bson.M{"_id": paymentID, "business_id": businessID}).Decode(&p); err != nil {
			if err == mongo.ErrNoDocuments {
				return nil, ErrNotFound
			}
			return nil, err
		}
		if p.Voided {
			return nil, ErrPaymentVoided
		}

		for _, a := range p.Allocations {
			var inv models.Invoice
			if err := r.db.Collection("invoices").FindOne(sc,
				bson.M{"_id": a.InvoiceID, "business_id": businessID}).Decode(&inv); err != nil {
				if err == mongo.ErrNoDocuments {
					continue
				}
				return nil, err
			}
			newPaid := inv.PaidPaise - a.AmountPaise
			if newPaid < 0 {
				newPaid = 0
			}
			status := "partial"
			if newPaid <= 0 {
				status = "unpaid"
			} else if newPaid >= inv.ReceivablePaise {
				status = "paid"
			}
			if _, err := r.db.Collection("invoices").UpdateOne(sc,
				bson.M{"_id": a.InvoiceID, "business_id": businessID},
				bson.M{"$set": bson.M{"paid_paise": newPaid, "status": status}},
			); err != nil {
				return nil, err
			}
		}

		if _, err := r.db.Collection("ledger_entries").InsertOne(sc, models.LedgerEntry{
			ID: primitive.NewObjectID(), BusinessID: businessID, CustomerID: p.CustomerID,
			EntryType: "debit", AmountPaise: p.AmountPaise, Reason: "payment_void",
			ReferenceKind: "payment", ReferenceID: p.ID, CreatedAt: now,
		}); err != nil {
			return nil, err
		}

		if _, err := r.db.Collection("customers").UpdateOne(sc,
			bson.M{"_id": p.CustomerID, "business_id": businessID},
			bson.M{"$inc": bson.M{"balance_paise": p.AmountPaise}, "$set": bson.M{"updated_at": now}},
		); err != nil {
			return nil, err
		}

		if _, err := r.db.Collection("payments").UpdateOne(sc,
			bson.M{"_id": p.ID, "business_id": businessID},
			bson.M{"$set": bson.M{"voided": true, "voided_at": now}},
		); err != nil {
			return nil, err
		}
		if err := r.writeAudit(sc, models.AuditEvent{
			BusinessID: businessID, UserID: userID,
			Action: "payment.void", TargetKind: "payment", TargetID: p.ID,
			AmountPaise: p.AmountPaise, At: now,
		}); err != nil {
			return nil, err
		}

		p.Voided = true
		p.VoidedAt = now
		out = &p
		return nil, nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// CreateCustomerWithOpening writes the customer and an opening debit together,
// so migrating off a paper khata is a single atomic step.
func (r *Repo) CreateCustomerWithOpening(ctx context.Context, c *models.Customer, openingPaise int64) error {
	sess, err := r.db.Client().StartSession()
	if err != nil {
		return err
	}
	defer sess.EndSession(ctx)

	now := time.Now().UTC()
	c.BalancePaise = openingPaise

	_, err = sess.WithTransaction(ctx, func(sc mongo.SessionContext) (any, error) {
		if _, err := r.db.Collection("customers").InsertOne(sc, c); err != nil {
			return nil, err
		}
		if openingPaise > 0 {
			entry := models.LedgerEntry{
				ID:          primitive.NewObjectID(),
				BusinessID:  c.BusinessID,
				CustomerID:  c.ID,
				EntryType:   "debit",
				AmountPaise: openingPaise,
				Reason:      "opening",
				CreatedAt:   now,
			}
			if _, err := r.db.Collection("ledger_entries").InsertOne(sc, entry); err != nil {
				return nil, err
			}
		}
		if err := r.writeAudit(sc, models.AuditEvent{
			BusinessID: c.BusinessID, UserID: c.CreatedBy,
			Action: "customer.create", TargetKind: "customer", TargetID: c.ID,
			AmountPaise: openingPaise, Summary: c.Name, At: now,
		}); err != nil {
			return nil, err
		}
		return nil, nil
	})
	if mongo.IsDuplicateKeyError(err) {
		return ErrPhoneTaken
	}
	return err
}

// ListPayments returns the newest payments for the workspace. The payments
// collection is the receipt log; the ledger remains the balance source.
func (r *Repo) ListPayments(ctx context.Context, businessID primitive.ObjectID, limit int64) ([]models.Payment, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	cur, err := r.db.Collection("payments").Find(ctx,
		bson.M{"business_id": businessID},
		options.Find().SetSort(bson.D{{Key: "received_at", Value: -1}}).SetLimit(limit),
	)
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	out := make([]models.Payment, 0, limit)
	if err := cur.All(ctx, &out); err != nil {
		return nil, err
	}
	return out, nil
}
