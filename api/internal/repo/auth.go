package repo

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// RevokeToken durably records a JWT ID until its natural expiry. MongoDB is the
// source of truth so a Redis restart cannot resurrect a logged-out token.
func (r *Repo) RevokeToken(ctx context.Context, jti string, userID primitive.ObjectID, expires time.Time) error {
	_, err := r.db.Collection("revoked_tokens").UpdateOne(ctx,
		bson.M{"_id": jti},
		bson.M{"$setOnInsert": bson.M{
			"user_id":    userID,
			"expires_at": expires.UTC(),
			"revoked_at": time.Now().UTC(),
		}},
		options.Update().SetUpsert(true),
	)
	return err
}

func (r *Repo) TokenRevoked(ctx context.Context, jti string) (bool, error) {
	n, err := r.db.Collection("revoked_tokens").CountDocuments(ctx, bson.M{"_id": jti}, options.Count().SetLimit(1))
	if err != nil {
		return false, err
	}
	return n > 0, nil
}
