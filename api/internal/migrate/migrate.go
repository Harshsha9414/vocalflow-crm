package migrate

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// M0 creates the collections the auth + onboarding path needs, plus every
// collection the later milestones will use, so the shape of the database is
// visible from day one. Validators are deliberately permissive: required fields
// only, additional properties allowed. Strictness lives in Go validators, where
// it can produce a good error message.
type spec struct {
	name      string
	validator bson.M
	indexes   []mongo.IndexModel
}

func Run(ctx context.Context, db *mongo.Database) error {
	for _, s := range specs() {
		if err := ensureCollection(ctx, db, s); err != nil {
			return err
		}
		if len(s.indexes) > 0 {
			if _, err := db.Collection(s.name).Indexes().CreateMany(ctx, s.indexes); err != nil {
				return err
			}
		}
	}

	_, err := db.Collection("schema_migrations").UpdateOne(ctx,
		bson.M{"_id": "m0"}, bson.M{"$setOnInsert": bson.M{"applied_at": time.Now().UTC()}},
		options.Update().SetUpsert(true))
	if err != nil {
		return err
	}

	slog.Info("migrations applied", "collections", len(specs()))
	return nil
}

func ensureCollection(ctx context.Context, db *mongo.Database, s spec) error {
	opts := options.CreateCollection()
	if s.validator != nil {
		opts.SetValidator(s.validator).
			SetValidationLevel("strict").
			SetValidationAction("error")
	}

	err := db.CreateCollection(ctx, s.name, opts)
	if err != nil {
		var cmdErr mongo.CommandError
		if !errors.As(err, &cmdErr) || cmdErr.Code != 48 { // 48 = NamespaceExists
			return err
		}
	}

	// Keep validators in sync on an existing database. collMod is idempotent.
	if s.validator != nil {
		cmd := bson.D{
			{Key: "collMod", Value: s.name},
			{Key: "validator", Value: s.validator},
			{Key: "validationLevel", Value: "strict"},
			{Key: "validationAction", Value: "error"},
		}
		if err := db.RunCommand(ctx, cmd).Err(); err != nil {
			return err
		}
	}
	return nil
}

func req(fields ...string) bson.M {
	return bson.M{"$jsonSchema": bson.M{
		"bsonType":   "object",
		"required":   fields,
		"properties": bson.M{},
	}}
}

func specs() []spec {
	return []spec{
		{
			name: "users",
			validator: bson.M{"$jsonSchema": bson.M{
				"bsonType": "object",
				"required": []string{"email", "password_hash", "name", "role", "created_at"},
				"properties": bson.M{
					"email":         bson.M{"bsonType": "string"},
					"password_hash": bson.M{"bsonType": "string"},
					"name":          bson.M{"bsonType": "string"},
					"role":          bson.M{"enum": []string{"owner"}},
					"business_id":   bson.M{"bsonType": []string{"objectId", "null"}},
				},
			}},
			indexes: []mongo.IndexModel{
				{Keys: bson.D{{Key: "email", Value: 1}}, Options: options.Index().SetUnique(true)},
			},
		},
		{
			name:      "businesses",
			validator: req("name", "created_at"),
		},
		{
			name: "customers",
			validator: bson.M{"$jsonSchema": bson.M{
				"bsonType": "object",
				"required": []string{"business_id", "name", "balance_paise", "is_walkin", "created_at"},
				"properties": bson.M{
					"business_id":   bson.M{"bsonType": "objectId"},
					"name":          bson.M{"bsonType": "string"},
					"balance_paise": bson.M{"bsonType": "long"},
					"is_walkin":     bson.M{"bsonType": "bool"},
				},
			}},
			indexes: []mongo.IndexModel{
				{
					Keys: bson.D{{Key: "business_id", Value: 1}, {Key: "phone", Value: 1}},
					Options: options.Index().SetUnique(true).
						SetPartialFilterExpression(bson.M{"phone": bson.M{"$type": "string"}, "is_walkin": false}),
				},
				{
					Keys:    bson.D{{Key: "business_id", Value: 1}, {Key: "is_walkin", Value: 1}},
					Options: options.Index().SetUnique(true).SetPartialFilterExpression(bson.M{"is_walkin": true}),
				},
				{Keys: bson.D{{Key: "business_id", Value: 1}, {Key: "name_normalized", Value: 1}}},
			},
		},
		{
			name:      "items",
			validator: req("business_id", "name", "unit"),
			indexes: []mongo.IndexModel{
				{Keys: bson.D{{Key: "business_id", Value: 1}, {Key: "name_normalized", Value: 1}}, Options: options.Index().SetUnique(true)},
				{Keys: bson.D{{Key: "business_id", Value: 1}, {Key: "aliases", Value: 1}}},
				{Keys: bson.D{{Key: "business_id", Value: 1}, {Key: "qty_on_hand", Value: 1}}},
			},
		},
		{
			name:      "stock_movements",
			validator: req("business_id", "item_id", "type", "qty_delta", "created_at"),
			indexes: []mongo.IndexModel{
				{Keys: bson.D{{Key: "business_id", Value: 1}, {Key: "item_id", Value: 1}, {Key: "created_at", Value: -1}}},
				{Keys: bson.D{{Key: "business_id", Value: 1}, {Key: "created_at", Value: -1}}},
			},
		},
		{
			name:      "invoices",
			validator: req("business_id", "number", "fy", "seq", "total_paise", "status", "created_at"),
			indexes: []mongo.IndexModel{
				{Keys: bson.D{{Key: "business_id", Value: 1}, {Key: "fy", Value: 1}, {Key: "seq", Value: 1}}, Options: options.Index().SetUnique(true)},
				{Keys: bson.D{{Key: "business_id", Value: 1}, {Key: "idempotency_key", Value: 1}}, Options: options.Index().SetUnique(true)},
				{Keys: bson.D{{Key: "business_id", Value: 1}, {Key: "customer_id", Value: 1}, {Key: "issued_at", Value: -1}}},
			},
		},
		{
			name:      "payments",
			validator: req("business_id", "customer_id", "amount_paise", "created_at"),
			indexes: []mongo.IndexModel{
				{Keys: bson.D{{Key: "business_id", Value: 1}, {Key: "customer_id", Value: 1}, {Key: "received_at", Value: -1}}},
				{Keys: bson.D{{Key: "business_id", Value: 1}, {Key: "idempotency_key", Value: 1}},
					Options: options.Index().SetUnique(true).SetPartialFilterExpression(bson.M{"idempotency_key": bson.M{"$gt": ""}})},
			},
		},
		{
			name:      "ledger_entries",
			validator: req("business_id", "customer_id", "entry_type", "amount_paise", "created_at"),
			indexes: []mongo.IndexModel{
				{Keys: bson.D{{Key: "business_id", Value: 1}, {Key: "customer_id", Value: 1}, {Key: "created_at", Value: -1}}},
			},
		},
		{
			name:      "counters",
			validator: nil,
		},
		{
			name:      "revoked_tokens",
			validator: req("user_id", "expires_at"),
			indexes: []mongo.IndexModel{
				{Keys: bson.D{{Key: "expires_at", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0)},
			},
		},
		{
			name:      "notes",
			validator: req("business_id", "customer_id", "body", "created_at"),
			indexes: []mongo.IndexModel{
				{Keys: bson.D{{Key: "business_id", Value: 1}, {Key: "customer_id", Value: 1}, {Key: "created_at", Value: -1}}},
			},
		},
		{
			name:      "voice_sessions",
			validator: req("business_id", "user_id", "started_at"),
			indexes: []mongo.IndexModel{
				{Keys: bson.D{{Key: "started_at", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(30 * 24 * 60 * 60)},
			},
		},
		{
			name:      "audit_log",
			validator: req("business_id", "action", "at"),
			indexes: []mongo.IndexModel{
				{Keys: bson.D{{Key: "business_id", Value: 1}, {Key: "at", Value: -1}}},
			},
		},
		{
			name:      "idempotency_keys",
			validator: req("business_id", "endpoint", "created_at"),
			indexes: []mongo.IndexModel{
				{Keys: bson.D{{Key: "created_at", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(24 * 60 * 60)},
			},
		},
		{
			name:      "schema_migrations",
			validator: nil,
		},
	}
}
