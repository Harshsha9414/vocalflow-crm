package repo

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

type SalesSummary struct {
	From time.Time
	To   time.Time
	// TotalPaise is the sum of non-void invoices issued in the range.
	TotalPaise int64
	Count      int64
	// PaidPaise is what those invoices have already received; UdhaarPaise is
	// TotalPaise minus PaidPaise — the udhaar created by this range's bills.
	PaidPaise   int64
	UdhaarPaise int64
	// ReceivedPaise is money actually received in the range across all
	// payment records (any mode, void excluded) — including payments against
	// older bills. This is "aaj kitna cash mila".
	ReceivedPaise int64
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
			"paid":  bson.M{"$sum": "$paid_paise"},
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
			Paid  int64 `bson:"paid"`
			Count int64 `bson:"count"`
		}
		if err := cur.Decode(&row); err != nil {
			return SalesSummary{}, err
		}
		out.TotalPaise = row.Total
		out.PaidPaise = row.Paid
		out.UdhaarPaise = row.Total - row.Paid
		out.Count = row.Count
	}
	if err := cur.Err(); err != nil {
		return SalesSummary{}, err
	}

	// Money actually received in the range, across every payment record. The
	// owner asks "aaj kitna cash mila" about the till, not about today's bills.
	payPipeline := mongo.Pipeline{
		{{Key: "$match", Value: bson.M{
			"business_id": businessID,
			"voided":      bson.M{"$ne": true},
			"received_at": bson.M{"$gte": from, "$lte": to},
		}}},
		{{Key: "$group", Value: bson.M{
			"_id":      nil,
			"received": bson.M{"$sum": "$amount_paise"},
		}}},
	}
	payCur, err := r.db.Collection("payments").Aggregate(ctx, payPipeline)
	if err != nil {
		return SalesSummary{}, err
	}
	defer payCur.Close(ctx)
	if payCur.Next(ctx) {
		var row struct {
			Received int64 `bson:"received"`
		}
		if err := payCur.Decode(&row); err != nil {
			return SalesSummary{}, err
		}
		out.ReceivedPaise = row.Received
	}
	return out, payCur.Err()
}

func (r *Repo) CountInvoices(ctx context.Context, businessID primitive.ObjectID) (int64, error) {
	return r.db.Collection("invoices").CountDocuments(ctx, bson.M{"business_id": businessID, "is_demo": bson.M{"$ne": true}})
}
