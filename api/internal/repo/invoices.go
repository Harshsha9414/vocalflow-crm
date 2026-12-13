package repo

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"vocalflow/api/internal/billing"
	"vocalflow/api/internal/models"
)

var (
	ErrInsufficientStock  = errors.New("repo: insufficient stock")
	ErrInvoiceNotVoidable = errors.New("repo: invoice is not voidable")
)

func (r *Repo) CustomerByID(ctx context.Context, businessID, id primitive.ObjectID) (*models.Customer, error) {
	var c models.Customer
	err := r.db.Collection("customers").FindOne(ctx, bson.M{"_id": id, "business_id": businessID}).Decode(&c)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (r *Repo) InvoiceByID(ctx context.Context, businessID, id primitive.ObjectID) (*models.Invoice, error) {
	var inv models.Invoice
	err := r.db.Collection("invoices").FindOne(ctx, bson.M{"_id": id, "business_id": businessID}).Decode(&inv)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &inv, nil
}

func (r *Repo) InvoiceByKey(ctx context.Context, businessID primitive.ObjectID, key string) (*models.Invoice, error) {
	var inv models.Invoice
	err := r.db.Collection("invoices").FindOne(ctx, bson.M{
		"business_id": businessID, "idempotency_key": key,
	}).Decode(&inv)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &inv, nil
}

func (r *Repo) ListInvoices(ctx context.Context, businessID primitive.ObjectID, limit int64) ([]models.Invoice, error) {
	if limit <= 0 || limit > 1000 {
		limit = 50
	}
	cur, err := r.db.Collection("invoices").Find(ctx,
		bson.M{"business_id": businessID},
		options.Find().SetSort(bson.D{{Key: "issued_at", Value: -1}}).SetLimit(limit),
	)
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)

	out := make([]models.Invoice, 0, 16)
	if err := cur.All(ctx, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// CreateInvoice is the single write path for a bill. It allocates the number,
// inserts the invoice, decrements stock, writes the ledger debit and updates the
// customer balance in one transaction. Any failure rolls back all of it.
func (r *Repo) CreateInvoice(
	ctx context.Context,
	inv *models.Invoice,
	movements []models.StockMovement,
	debit *models.LedgerEntry,
	prefix string,
) (*models.Invoice, error) {
	if inv.IdempotencyKey != "" {
		if existing, err := r.InvoiceByKey(ctx, inv.BusinessID, inv.IdempotencyKey); err == nil {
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
		counterKey := "invoice:" + inv.BusinessID.Hex() + ":" + inv.FY

		var counter struct {
			Seq int `bson:"seq"`
		}
		if err := r.db.Collection("counters").FindOneAndUpdate(sc,
			bson.M{"_id": counterKey},
			bson.M{"$inc": bson.M{"seq": 1}, "$set": bson.M{"business_id": inv.BusinessID, "fy": inv.FY}},
			options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After),
		).Decode(&counter); err != nil {
			return nil, err
		}

		// An existing advance is a credit already sitting in the ledger. It
		// offsets this invoice implicitly, so we must NOT write another credit.
		// We only record how much of the invoice it covers.
		var customer models.Customer
		if err := r.db.Collection("customers").FindOne(sc,
			bson.M{"_id": inv.CustomerID, "business_id": inv.BusinessID}).Decode(&customer); err != nil {
			return nil, err
		}
		applied := int64(0)
		if customer.BalancePaise < 0 {
			applied = -customer.BalancePaise
			if applied > inv.TotalPaise {
				applied = inv.TotalPaise
			}
		}
		inv.AdvanceAppliedPaise = applied
		inv.ReceivablePaise = inv.TotalPaise - applied
		if inv.ReceivablePaise == 0 {
			inv.Status = "paid"
		} else {
			inv.Status = "unpaid"
		}

		inv.Seq = counter.Seq
		inv.Number = billing.InvoiceNumber(prefix, inv.FY, inv.Seq)
		if _, err := r.db.Collection("invoices").InsertOne(sc, inv); err != nil {
			return nil, err
		}

		for i := range movements {
			mv := &movements[i]
			mv.BusinessID = inv.BusinessID
			if mv.CreatedAt.IsZero() {
				mv.CreatedAt = now
			}

			var item models.Item
			if err := r.db.Collection("items").FindOne(sc,
				bson.M{"_id": mv.ItemID, "business_id": inv.BusinessID}).Decode(&item); err != nil {
				return nil, err
			}
			mv.QtyBefore = item.QtyOnHand

			filter := bson.M{"_id": mv.ItemID, "business_id": inv.BusinessID}
			if mv.QtyDelta < 0 {
				filter["qty_on_hand"] = bson.M{"$gte": -mv.QtyDelta}
			}
			res, err := r.db.Collection("items").UpdateOne(sc, filter,
				bson.M{"$inc": bson.M{"qty_on_hand": mv.QtyDelta}, "$set": bson.M{"updated_at": now}},
			)
			if err != nil {
				return nil, err
			}
			if res.MatchedCount == 0 {
				return nil, ErrInsufficientStock
			}
			mv.QtyAfter = mv.QtyBefore + mv.QtyDelta
			if _, err := r.db.Collection("stock_movements").InsertOne(sc, mv); err != nil {
				return nil, err
			}
		}

		if debit != nil {
			debit.BusinessID = inv.BusinessID
			debit.CustomerID = inv.CustomerID
			if debit.CreatedAt.IsZero() {
				debit.CreatedAt = now
			}
			if _, err := r.db.Collection("ledger_entries").InsertOne(sc, debit); err != nil {
				return nil, err
			}
		}

		if _, err := r.db.Collection("customers").UpdateOne(sc,
			bson.M{"_id": inv.CustomerID, "business_id": inv.BusinessID},
			bson.M{"$inc": bson.M{"balance_paise": inv.TotalPaise}, "$set": bson.M{"updated_at": now}},
		); err != nil {
			return nil, err
		}

		if err := r.writeAudit(sc, models.AuditEvent{
			BusinessID: inv.BusinessID, UserID: inv.CreatedBy,
			Action: "invoice.create", TargetKind: "invoice", TargetID: inv.ID,
			AmountPaise: inv.TotalPaise, Summary: inv.Number, TurnID: inv.TurnID, At: now,
		}); err != nil {
			return nil, err
		}

		return nil, nil
	})

	if err != nil {
		if mongo.IsDuplicateKeyError(err) && inv.IdempotencyKey != "" {
			if existing, e := r.InvoiceByKey(ctx, inv.BusinessID, inv.IdempotencyKey); e == nil {
				return existing, nil
			}
		}
		return nil, err
	}
	return inv, nil
}

// VoidInvoice reverses the stock and the receivable, and never deletes anything.
// Only unpaid invoices can be voided in the MVP.
func (r *Repo) VoidInvoice(ctx context.Context, businessID, invoiceID primitive.ObjectID, reason string, userID primitive.ObjectID) (*models.Invoice, error) {
	sess, err := r.db.Client().StartSession()
	if err != nil {
		return nil, err
	}
	defer sess.EndSession(ctx)

	now := time.Now().UTC()

	_, err = sess.WithTransaction(ctx, func(sc mongo.SessionContext) (any, error) {
		var inv models.Invoice
		if err := r.db.Collection("invoices").FindOne(sc,
			bson.M{"_id": invoiceID, "business_id": businessID}).Decode(&inv); err != nil {
			if errors.Is(err, mongo.ErrNoDocuments) {
				return nil, ErrNotFound
			}
			return nil, err
		}
		if inv.Status == "void" || inv.PaidPaise != 0 {
			return nil, ErrInvoiceNotVoidable
		}

		for _, line := range inv.Lines {
			if line.ItemID.IsZero() {
				continue
			}
			var item models.Item
			if err := r.db.Collection("items").FindOne(sc,
				bson.M{"_id": line.ItemID, "business_id": businessID}).Decode(&item); err != nil {
				if errors.Is(err, mongo.ErrNoDocuments) {
					continue
				}
				return nil, err
			}
			mv := models.StockMovement{
				ID:         primitive.NewObjectID(),
				BusinessID: businessID,
				ItemID:     line.ItemID,
				Type:       "void_reversal",
				QtyDelta:   line.Qty,
				QtyBefore:  item.QtyOnHand,
				QtyAfter:   item.QtyOnHand + line.Qty,
				Unit:       line.Unit,
				Reason:     "invoice void",
				CreatedBy:  userID,
				CreatedAt:  now,
			}
			if _, err := r.db.Collection("items").UpdateOne(sc,
				bson.M{"_id": line.ItemID, "business_id": businessID},
				bson.M{"$inc": bson.M{"qty_on_hand": line.Qty}, "$set": bson.M{"updated_at": now}},
			); err != nil {
				return nil, err
			}
			if _, err := r.db.Collection("stock_movements").InsertOne(sc, mv); err != nil {
				return nil, err
			}
		}

		if _, err := r.db.Collection("ledger_entries").InsertOne(sc, bson.M{
			"_id":                   primitive.NewObjectID(),
			"business_id":           businessID,
			"customer_id":           inv.CustomerID,
			"entry_type":            "credit",
			"amount_paise":          inv.TotalPaise,
			"reason":                "void_reversal",
			"reference_kind":        "invoice",
			"reference_id":          inv.ID,
			"running_balance_paise": 0,
			"created_at":            now,
		}); err != nil {
			return nil, err
		}

		if _, err := r.db.Collection("customers").UpdateOne(sc,
			bson.M{"_id": inv.CustomerID, "business_id": businessID},
			bson.M{"$inc": bson.M{"balance_paise": -inv.TotalPaise}, "$set": bson.M{"updated_at": now}},
		); err != nil {
			return nil, err
		}

		if _, err := r.db.Collection("invoices").UpdateOne(sc,
			bson.M{"_id": invoiceID, "business_id": businessID},
			bson.M{"$set": bson.M{"status": "void", "voided_at": now, "void_reason": reason}},
		); err != nil {
			return nil, err
		}

		if err := r.writeAudit(sc, models.AuditEvent{
			BusinessID: businessID, UserID: userID,
			Action: "invoice.void", TargetKind: "invoice", TargetID: inv.ID,
			AmountPaise: inv.TotalPaise, Summary: inv.Number, At: now,
		}); err != nil {
			return nil, err
		}

		return nil, nil
	})
	if err != nil {
		return nil, err
	}
	return r.InvoiceByID(ctx, businessID, invoiceID)
}
