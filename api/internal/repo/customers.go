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

var ErrPhoneTaken = errors.New("repo: phone already registered")

func (r *Repo) CreateCustomer(ctx context.Context, c *models.Customer) error {
	_, err := r.db.Collection("customers").InsertOne(ctx, c)
	if mongo.IsDuplicateKeyError(err) {
		return ErrPhoneTaken
	}
	return err
}

func (r *Repo) CustomerByPhone(ctx context.Context, businessID primitive.ObjectID, phone string) (*models.Customer, error) {
	var c models.Customer
	err := r.db.Collection("customers").FindOne(ctx, bson.M{
		"business_id": businessID,
		"phone":       phone,
		"is_walkin":   false,
	}).Decode(&c)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// ListCustomers excludes the walk-in bucket: it is an aggregation device, not a
// person the owner ever wants to see in a list.
func (r *Repo) ListCustomers(ctx context.Context, businessID primitive.ObjectID, limit int64) ([]models.Customer, error) {
	if limit <= 0 || limit > 1000 {
		limit = 50
	}
	cur, err := r.db.Collection("customers").Find(ctx,
		bson.M{"business_id": businessID, "is_walkin": false},
		options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}}).SetLimit(limit),
	)
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)

	out := make([]models.Customer, 0, limit)
	if err := cur.All(ctx, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *Repo) WalkinCustomer(ctx context.Context, businessID primitive.ObjectID) (*models.Customer, error) {
	var c models.Customer
	err := r.db.Collection("customers").FindOne(ctx, bson.M{
		"business_id": businessID, "is_walkin": true,
	}).Decode(&c)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// CustomerHistory counts the records that pin a customer in the books.
// A customer with bills, payments or ledger entries cannot be deleted:
// history is append-only, so void or reconcile first.
func (r *Repo) CustomerHistory(ctx context.Context, businessID, customerID primitive.ObjectID) (invoices, payments, ledger int64, err error) {
	filter := bson.M{"business_id": businessID, "customer_id": customerID}
	if invoices, err = r.db.Collection("invoices").CountDocuments(ctx, filter); err != nil {
		return 0, 0, 0, err
	}
	if payments, err = r.db.Collection("payments").CountDocuments(ctx, filter); err != nil {
		return 0, 0, 0, err
	}
	if ledger, err = r.db.Collection("ledger_entries").CountDocuments(ctx, filter); err != nil {
		return 0, 0, 0, err
	}
	return invoices, payments, ledger, nil
}

// CustomerIDsHavingHistory returns the customers that own any invoice, payment
// or ledger entry — the exact history set DeleteCustomer refuses to delete.
// The activity timeline uses it to render Revert hints without a per-customer
// round trip.
func (r *Repo) CustomerIDsHavingHistory(ctx context.Context, businessID primitive.ObjectID) (map[primitive.ObjectID]bool, error) {
	out := map[primitive.ObjectID]bool{}
	for _, coll := range []string{"invoices", "payments", "ledger_entries"} {
		ids, err := r.db.Collection(coll).Distinct(ctx, "customer_id", bson.M{"business_id": businessID})
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			if oid, ok := id.(primitive.ObjectID); ok {
				out[oid] = true
			}
		}
	}
	return out, nil
}

// ItemIDsHavingHistory returns the items that appear in any sale or void
// reversal movement, or in any non-void invoice line — the exact history set
// DeleteItem refuses to delete. The activity timeline uses it for Revert hints
// without a per-item round trip.
func (r *Repo) ItemIDsHavingHistory(ctx context.Context, businessID primitive.ObjectID) (map[primitive.ObjectID]bool, error) {
	collect := func(ids []any, out map[primitive.ObjectID]bool) {
		for _, id := range ids {
			if oid, ok := id.(primitive.ObjectID); ok && oid != primitive.NilObjectID {
				out[oid] = true
			}
		}
	}
	out := map[primitive.ObjectID]bool{}
	ids, err := r.db.Collection("stock_movements").Distinct(ctx, "item_id", bson.M{
		"business_id": businessID,
		"type":        bson.M{"$in": []string{"sale", "void_reversal"}},
	})
	if err != nil {
		return nil, err
	}
	collect(ids, out)
	ids, err = r.db.Collection("invoices").Distinct(ctx, "lines.item_id", bson.M{
		"business_id": businessID,
		"status":      bson.M{"$ne": "void"},
	})
	if err != nil {
		return nil, err
	}
	collect(ids, out)
	return out, nil
}

// DeleteCustomer removes a customer and their plain-text notes. Callers must
// refuse when CustomerHistory is non-zero; this function is the dumb writer.
// UpdateCustomer applies an allowlisted patch and writes its audit event in the
// same transaction. The walk-in customer is not editable.
func (r *Repo) UpdateCustomer(ctx context.Context, businessID, customerID primitive.ObjectID, set bson.M, audit models.AuditEvent) (*models.Customer, error) {
	sess, err := r.db.Client().StartSession()
	if err != nil {
		return nil, err
	}
	defer sess.EndSession(ctx)

	_, err = sess.WithTransaction(ctx, func(sc mongo.SessionContext) (any, error) {
		res, err := r.db.Collection("customers").UpdateOne(sc,
			bson.M{"_id": customerID, "business_id": businessID, "is_walkin": false},
			bson.M{"$set": set},
		)
		if err != nil {
			if mongo.IsDuplicateKeyError(err) {
				return nil, ErrPhoneTaken
			}
			return nil, err
		}
		if res.MatchedCount == 0 {
			return nil, ErrNotFound
		}
		if err := r.writeAudit(sc, audit); err != nil {
			return nil, err
		}
		return nil, nil
	})
	if err != nil {
		return nil, err
	}
	return r.CustomerByID(ctx, businessID, customerID)
}

func (r *Repo) DeleteCustomer(ctx context.Context, businessID, customerID, userID primitive.ObjectID) error {
	sess, err := r.db.Client().StartSession()
	if err != nil {
		return err
	}
	defer sess.EndSession(ctx)

	now := time.Now().UTC()
	_, err = sess.WithTransaction(ctx, func(sc mongo.SessionContext) (any, error) {
		filter := bson.M{"_id": customerID, "business_id": businessID, "is_walkin": false}
		var customer models.Customer
		if err := r.db.Collection("customers").FindOne(sc, filter).Decode(&customer); err != nil {
			if errors.Is(err, mongo.ErrNoDocuments) {
				return nil, ErrNotFound
			}
			return nil, err
		}

		invoices, payments, ledger, err := r.CustomerHistory(sc, businessID, customerID)
		if err != nil {
			return nil, err
		}
		if invoices+payments+ledger > 0 {
			return nil, ErrCustomerHasHistory
		}
		res, err := r.db.Collection("customers").DeleteOne(sc, filter)
		if err != nil {
			return nil, err
		}
		if res.DeletedCount == 0 {
			return nil, ErrNotFound
		}
		if _, err := r.db.Collection("notes").DeleteMany(sc,
			bson.M{"business_id": businessID, "customer_id": customerID}); err != nil {
			return nil, err
		}
		if err := r.writeAudit(sc, models.AuditEvent{
			BusinessID: businessID, UserID: userID,
			Action: "customer.delete", TargetKind: "customer", TargetID: customerID,
			Summary: customer.Name, At: now,
		}); err != nil {
			return nil, err
		}
		return nil, nil
	})
	return err
}
