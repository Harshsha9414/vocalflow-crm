package repo

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"

	"vocalflow/api/internal/models"
)

func (r *Repo) ListNotes(ctx context.Context, businessID, customerID primitive.ObjectID, limit int64) ([]models.Note, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	cur, err := r.db.Collection("notes").Find(ctx,
		bson.M{"business_id": businessID, "customer_id": customerID},
		options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}}).SetLimit(limit),
	)
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	out := make([]models.Note, 0, limit)
	if err := cur.All(ctx, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *Repo) CreateNote(ctx context.Context, note *models.Note) (*models.Note, error) {
	now := time.Now().UTC()
	if note.ID.IsZero() {
		note.ID = primitive.NewObjectID()
	}
	note.CreatedAt = now
	note.UpdatedAt = now
	if _, err := r.db.Collection("notes").InsertOne(ctx, note); err != nil {
		return nil, err
	}
	return note, nil
}

func (r *Repo) DeleteNote(ctx context.Context, businessID, customerID, id primitive.ObjectID) error {
	res, err := r.db.Collection("notes").DeleteOne(ctx, bson.M{
		"_id": id, "business_id": businessID, "customer_id": customerID,
	})
	if err != nil {
		return err
	}
	if res.DeletedCount == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repo) ListAllNotes(ctx context.Context, businessID primitive.ObjectID, limit int64) ([]models.Note, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	cur, err := r.db.Collection("notes").Find(ctx,
		bson.M{"business_id": businessID},
		options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}}).SetLimit(limit),
	)
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	out := make([]models.Note, 0, limit)
	if err := cur.All(ctx, &out); err != nil {
		return nil, err
	}
	return out, nil
}
