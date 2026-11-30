package repo

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

type SalesSummary struct {
	From       time.Time
	To         time.Time
	TotalPaise int64
	Count      int64
}

func (r *Repo) SalesSummary(ctx context.Context, businessID primitive.ObjectID, from, to time.Time) (SalesSummary, error) {
	pipeline := mongo.Pipeline{
		{{Key: "$match", Value: bson.M{
			"business_id": businessID,
			"status":      bson.M{"$ne": "void"},
			"issued_at":   bson.M{"$gte": from, "$lte": to},
		}}},
		{{Key: "$group", Value: bson.M{
			"_id":   nil,
			"total": bson.M{"$sum": "$total_paise"},
			"count": bson.M{"$sum": 1},
		}}},
	}

	cur, err := r.db.Collection("invoices").Aggregate(ctx, pipeline)
	if err != nil {
		return SalesSummary{}, err
	}
	defer cur.Close(ctx)

	out := SalesSummary{From: from, To: to}
	if cur.Next(ctx) {
		var row struct {
			Total int64 `bson:"total"`
			Count int64 `bson:"count"`
		}
		if err := cur.Decode(&row); err != nil {
			return SalesSummary{}, err
		}
		out.TotalPaise = row.Total
		out.Count = row.Count
	}
	return out, cur.Err()
}

func (r *Repo) CountInvoices(ctx context.Context, businessID primitive.ObjectID) (int64, error) {
	return r.db.Collection("invoices").CountDocuments(ctx, bson.M{"business_id": businessID, "is_demo": bson.M{"$ne": true}})
}
