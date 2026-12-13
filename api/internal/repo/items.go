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

func (r *Repo) ListItems(ctx context.Context, businessID primitive.ObjectID, limit int64) ([]models.Item, error) {
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	cur, err := r.db.Collection("items").Find(ctx,
		bson.M{"business_id": businessID},
		options.Find().SetSort(bson.D{{Key: "name_normalized", Value: 1}}).SetLimit(limit),
	)
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)

	out := make([]models.Item, 0, 16)
	if err := cur.All(ctx, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *Repo) ItemByID(ctx context.Context, businessID, id primitive.ObjectID) (*models.Item, error) {
	var item models.Item
	err := r.db.Collection("items").FindOne(ctx, bson.M{"_id": id, "business_id": businessID}).Decode(&item)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &item, nil
}

// CreateItemWithMovement writes a brand-new item and its first movement in one
// transaction, so an item can never exist with no history.
func (r *Repo) CreateItemWithMovement(ctx context.Context, item *models.Item, mv *models.StockMovement) error {
	if item.NameNormalized == "" {
		item.NameNormalized = normalizeName(item.Name)
	}
	sess, err := r.db.Client().StartSession()
	if err != nil {
		return err
	}
	defer sess.EndSession(ctx)

	_, err = sess.WithTransaction(ctx, func(sc mongo.SessionContext) (any, error) {
		if _, err := r.db.Collection("items").InsertOne(sc, item); err != nil {
			return nil, err
		}
		mv.ItemID = item.ID
		mv.BusinessID = item.BusinessID
		if _, err := r.db.Collection("stock_movements").InsertOne(sc, mv); err != nil {
			return nil, err
		}
		return nil, nil
	})
	return err
}

// ApplyMovement increments on-hand and appends the movement atomically.
func (r *Repo) ApplyMovement(ctx context.Context, businessID, itemID primitive.ObjectID, delta float64, mv *models.StockMovement) (*models.Item, error) {
	sess, err := r.db.Client().StartSession()
	if err != nil {
		return nil, err
	}
	defer sess.EndSession(ctx)

	now := time.Now().UTC()

	_, err = sess.WithTransaction(ctx, func(sc mongo.SessionContext) (any, error) {
		res, err := r.db.Collection("items").UpdateOne(sc,
			bson.M{"_id": itemID, "business_id": businessID},
			bson.M{"$inc": bson.M{"qty_on_hand": delta}, "$set": bson.M{"updated_at": now}},
		)
		if err != nil {
			return nil, err
		}
		if res.MatchedCount == 0 {
			return nil, ErrNotFound
		}
		mv.ItemID = itemID
		mv.BusinessID = businessID
		if _, err := r.db.Collection("stock_movements").InsertOne(sc, mv); err != nil {
			return nil, err
		}
		return nil, nil
	})
	if err != nil {
		return nil, err
	}
	return r.ItemByID(ctx, businessID, itemID)
}

func (r *Repo) ListMovements(ctx context.Context, businessID, itemID primitive.ObjectID, limit int64) ([]models.StockMovement, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	cur, err := r.db.Collection("stock_movements").Find(ctx,
		bson.M{"business_id": businessID, "item_id": itemID},
		options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}}).SetLimit(limit),
	)
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	out := make([]models.StockMovement, 0, limit)
	if err := cur.All(ctx, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ItemHasHistory reports whether the item appears in any live bill or sale.
// Sold stock is history and must never be deleted; only untouched catalogue
// entries (e.g. a mistyped name with no sales) can go.
func (r *Repo) ItemHasHistory(ctx context.Context, businessID, itemID primitive.ObjectID) (bool, error) {
	saleCount, err := r.db.Collection("stock_movements").CountDocuments(ctx, bson.M{
		"business_id": businessID, "item_id": itemID,
		"type": bson.M{"$in": []string{"sale", "void_reversal"}},
	})
	if err != nil {
		return false, err
	}
	if saleCount > 0 {
		return true, nil
	}
	invCount, err := r.db.Collection("invoices").CountDocuments(ctx, bson.M{
		"business_id": businessID, "status": bson.M{"$ne": "void"},
		"lines.item_id": itemID,
	})
	if err != nil {
		return false, err
	}
	return invCount > 0, nil
}

// DeleteItem removes an untouched catalogue entry and its movements. Items
// with bills or sales are refused with ErrItemHasHistory.
// UpdateItem applies an allowlisted patch and writes its audit event in the
// same transaction.
func (r *Repo) UpdateItem(ctx context.Context, businessID, itemID primitive.ObjectID, set bson.M, audit models.AuditEvent) (*models.Item, error) {
	sess, err := r.db.Client().StartSession()
	if err != nil {
		return nil, err
	}
	defer sess.EndSession(ctx)

	_, err = sess.WithTransaction(ctx, func(sc mongo.SessionContext) (any, error) {
		res, err := r.db.Collection("items").UpdateOne(sc,
			bson.M{"_id": itemID, "business_id": businessID},
			bson.M{"$set": set},
		)
		if err != nil {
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
	return r.ItemByID(ctx, businessID, itemID)
}

func (r *Repo) DeleteItem(ctx context.Context, businessID, itemID, userID primitive.ObjectID) error {
	if blocked, err := r.ItemHasHistory(ctx, businessID, itemID); err != nil {
		return err
	} else if blocked {
		return ErrItemHasHistory
	}

	sess, err := r.db.Client().StartSession()
	if err != nil {
		return err
	}
	defer sess.EndSession(ctx)

	now := time.Now().UTC()
	_, err = sess.WithTransaction(ctx, func(sc mongo.SessionContext) (any, error) {
		filter := bson.M{"_id": itemID, "business_id": businessID}
		var item models.Item
		if err := r.db.Collection("items").FindOne(sc, filter).Decode(&item); err != nil {
			if errors.Is(err, mongo.ErrNoDocuments) {
				return nil, ErrNotFound
			}
			return nil, err
		}

		if blocked, err := r.ItemHasHistory(sc, businessID, itemID); err != nil {
			return nil, err
		} else if blocked {
			return nil, ErrItemHasHistory
		}
		res, err := r.db.Collection("items").DeleteOne(sc, filter)
		if err != nil {
			return nil, err
		}
		if res.DeletedCount == 0 {
			return nil, ErrNotFound
		}
		if _, err := r.db.Collection("stock_movements").DeleteMany(sc,
			bson.M{"business_id": businessID, "item_id": itemID}); err != nil {
			return nil, err
		}
		if err := r.writeAudit(sc, models.AuditEvent{
			BusinessID: businessID, UserID: userID,
			Action: "item.delete", TargetKind: "item", TargetID: itemID,
			Summary: item.Name, At: now,
		}); err != nil {
			return nil, err
		}
		return nil, nil
	})
	return err
}
