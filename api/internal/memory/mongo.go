package memory

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// MongoStore persists memories and session summaries in the shop's existing
// MongoDB. No new database: two collections, both scoped by business_id.
type MongoStore struct {
	db *mongo.Database
}

func NewMongoStore(db *mongo.Database) *MongoStore {
	return &MongoStore{db: db}
}

// EnsureIndexes is idempotent and called once at startup.
func (s *MongoStore) EnsureIndexes(ctx context.Context) error {
	_, err := s.db.Collection("memories").Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "business_id", Value: 1}, {Key: "created_at", Value: -1}},
	})
	if err != nil {
		return fmt.Errorf("memory: memories index: %w", err)
	}
	_, err = s.db.Collection("session_summaries").Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "business_id", Value: 1}, {Key: "ended_at", Value: -1}},
	})
	if err != nil {
		return fmt.Errorf("memory: summaries index: %w", err)
	}
	return nil
}

type memoryDoc struct {
	ID         string    `bson:"_id"`
	BusinessID string    `bson:"business_id"`
	Fact       string    `bson:"fact"`
	Category   string    `bson:"category,omitempty"`
	EntityRef  string    `bson:"entity_ref,omitempty"`
	Embedding  []byte    `bson:"embedding"`
	CreatedAt  time.Time `bson:"created_at"`
	UpdatedAt  time.Time `bson:"updated_at"`
}

func (s *MongoStore) Save(ctx context.Context, m Memory) error {
	doc := memoryDoc{
		ID: m.ID, BusinessID: m.BusinessID, Fact: m.Fact,
		Category: m.Category, EntityRef: m.EntityRef,
		Embedding: encodeVector(m.Embedding),
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}
	_, err := s.db.Collection("memories").ReplaceOne(ctx,
		bson.M{"_id": m.ID, "business_id": m.BusinessID}, doc,
		options.Replace().SetUpsert(true))
	if err != nil {
		return fmt.Errorf("memory: save: %w", err)
	}
	return nil
}

func (s *MongoStore) Delete(ctx context.Context, businessID, memoryID string) error {
	_, err := s.db.Collection("memories").DeleteOne(ctx,
		bson.M{"_id": memoryID, "business_id": businessID})
	if err != nil {
		return fmt.Errorf("memory: delete: %w", err)
	}
	return nil
}

func (s *MongoStore) List(ctx context.Context, businessID string) ([]Memory, error) {
	cur, err := s.db.Collection("memories").Find(ctx,
		bson.M{"business_id": businessID},
		options.Find().SetSort(bson.D{{Key: "created_at", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("memory: list: %w", err)
	}
	defer cur.Close(ctx)

	var docs []memoryDoc
	if err := cur.All(ctx, &docs); err != nil {
		return nil, fmt.Errorf("memory: decode: %w", err)
	}
	out := make([]Memory, 0, len(docs))
	for _, d := range docs {
		out = append(out, Memory{
			ID: d.ID, BusinessID: d.BusinessID, Fact: d.Fact,
			Category: d.Category, EntityRef: d.EntityRef,
			Embedding: decodeVector(d.Embedding),
			CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt,
		})
	}
	return out, nil
}

// SaveSummary persists a Go-generated session summary. The caller passes the text,
// which is produced by Summarise, so no model ever authors it.
func (s *MongoStore) SaveSummary(ctx context.Context, businessID, text string, endedAt time.Time) error {
	if text == "" {
		return nil
	}
	_, err := s.db.Collection("session_summaries").InsertOne(ctx, bson.M{
		"business_id": businessID,
		"text":        text,
		"ended_at":    endedAt,
	})
	if err != nil {
		return fmt.Errorf("memory: save summary: %w", err)
	}
	return nil
}

// Summaries returns the most recent summaries for one business, newest first.
func (s *MongoStore) Summaries(ctx context.Context, businessID string, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 3
	}
	cur, err := s.db.Collection("session_summaries").Find(ctx,
		bson.M{"business_id": businessID},
		options.Find().SetSort(bson.D{{Key: "ended_at", Value: -1}}).SetLimit(int64(limit)))
	if err != nil {
		return nil, fmt.Errorf("memory: summaries: %w", err)
	}
	defer cur.Close(ctx)

	var docs []struct {
		Text string `bson:"text"`
	}
	if err := cur.All(ctx, &docs); err != nil {
		return nil, fmt.Errorf("memory: summaries decode: %w", err)
	}
	out := make([]string, 0, len(docs))
	for _, d := range docs {
		out = append(out, d.Text)
	}
	return out, nil
}

// encodeVector packs float32 as little-endian bytes. Stored as binary rather than
// JSON: 3 KB of bytes instead of 9 KB of text, and no float parsing on read.
func encodeVector(v []float32) []byte {
	out := make([]byte, 4*len(v))
	for i, f := range v {
		binary.LittleEndian.PutUint32(out[i*4:], math.Float32bits(f))
	}
	return out
}

func decodeVector(b []byte) []float32 {
	if len(b)%4 != 0 {
		return nil
	}
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return out
}

// Recent is the name the brain uses for the summary reader.
func (s *MongoStore) Recent(ctx context.Context, businessID string, limit int) ([]string, error) {
	return s.Summaries(ctx, businessID, limit)
}
