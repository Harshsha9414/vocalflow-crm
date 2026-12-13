package repo

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// UpdateVoiceEnrollment flips the per-user voice lock and stamps when the
// current voiceprint was enrolled. Disabling clears the stamp so a stale
// date can never read as a live enrollment.
func (r *Repo) UpdateVoiceEnrollment(ctx context.Context, userID primitive.ObjectID, enabled bool, enrolledAt *time.Time) error {
	update := bson.M{"$set": bson.M{"voice_verification_enabled": enabled}}
	if enabled && enrolledAt != nil {
		update["$set"].(bson.M)["voice_enrolled_at"] = enrolledAt.UTC()
	} else {
		update["$unset"] = bson.M{"voice_enrolled_at": ""}
	}
	res, err := r.db.Collection("users").UpdateOne(ctx, bson.M{"_id": userID}, update)
	if err != nil {
		return err
	}
	if res.MatchedCount == 0 {
		return ErrNotFound
	}
	return nil
}
