package repo

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"

	"vocalflow/api/internal/models"
)

var (
	ErrNotFound       = errors.New("repo: not found")
	ErrEmailTaken     = errors.New("repo: email already registered")
	ErrBusinessExists = errors.New("repo: user already has a business")
	// ErrItemHasHistory blocks item deletion when the item appears in bills
	// or sales: sold stock is history, not clutter.
	ErrItemHasHistory = errors.New("repo: item has history")
	// ErrCustomerHasHistory blocks a customer delete that would orphan bills,
	// payments or ledger entries. The check runs inside the delete transaction.
	ErrCustomerHasHistory = errors.New("repo: customer has history")
	// ErrPaymentVoided reports a double void of the same receipt.
	ErrPaymentVoided = errors.New("repo: payment already void")
)

type Repo struct {
	db *mongo.Database
}

func New(db *mongo.Database) *Repo { return &Repo{db: db} }

// --- users ---------------------------------------------------------------

func (r *Repo) CreateUser(ctx context.Context, u *models.User) error {
	u.Email = strings.ToLower(strings.TrimSpace(u.Email))
	u.Role = "owner"

	_, err := r.db.Collection("users").InsertOne(ctx, u)
	if mongo.IsDuplicateKeyError(err) {
		return ErrEmailTaken
	}
	return err
}

func (r *Repo) UserByEmail(ctx context.Context, email string) (*models.User, error) {
	var u models.User
	err := r.db.Collection("users").
		FindOne(ctx, bson.M{"email": strings.ToLower(strings.TrimSpace(email))}).
		Decode(&u)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (r *Repo) UserByID(ctx context.Context, id primitive.ObjectID) (*models.User, error) {
	var u models.User
	err := r.db.Collection("users").FindOne(ctx, bson.M{"_id": id}).Decode(&u)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (r *Repo) TouchLogin(ctx context.Context, id primitive.ObjectID) error {
	now := time.Now().UTC()
	_, err := r.db.Collection("users").
		UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": bson.M{"last_login_at": now}})
	return err
}

// --- businesses ----------------------------------------------------------

func (r *Repo) BusinessByID(ctx context.Context, id primitive.ObjectID) (*models.Business, error) {
	var b models.Business
	err := r.db.Collection("businesses").FindOne(ctx, bson.M{"_id": id}).Decode(&b)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// SaveBusiness creates the business on first call (language gate) and patches it
// afterwards (company name, industry, UPI). On creation it also writes the
// single walk-in "Cash Customer" (decision P16 / ADR 0007) inside the same
// transaction, so a half-created business can never exist.
func (r *Repo) SaveBusiness(ctx context.Context, user *models.User, set bson.M) (*models.Business, error) {
	now := time.Now().UTC()

	if user.BusinessID != nil {
		set["updated_at"] = now
		if _, err := r.db.Collection("businesses").
			UpdateOne(ctx, bson.M{"_id": *user.BusinessID}, bson.M{"$set": set}); err != nil {
			return nil, err
		}
		return r.BusinessByID(ctx, *user.BusinessID)
	}

	bizID := primitive.NewObjectID()
	walkinID := primitive.NewObjectID()

	doc := bson.M{
		"_id":                bizID,
		"name":               "",
		"name_normalized":    "",
		"gst_enabled":        false,
		"gst_inclusive":      false,
		"upi_deferred":       false,
		"voice_language":     "en",
		"tts_provider":       "off",
		"walkin_customer_id": walkinID,
		"created_at":         now,
		"updated_at":         now,
	}
	for k, v := range set {
		doc[k] = v
	}

	sess, err := r.db.Client().StartSession()
	if err != nil {
		return nil, err
	}
	defer sess.EndSession(ctx)

	_, err = sess.WithTransaction(ctx, func(sc mongo.SessionContext) (any, error) {
		// Conditional update: only one concurrent request can attach a business.
		res, err := r.db.Collection("users").UpdateOne(sc,
			bson.M{"_id": user.ID, "business_id": bson.M{"$exists": false}},
			bson.M{"$set": bson.M{"business_id": bizID}},
		)
		if err != nil {
			return nil, err
		}
		if res.MatchedCount == 0 {
			return nil, ErrBusinessExists
		}

		if _, err := r.db.Collection("businesses").InsertOne(sc, doc); err != nil {
			return nil, err
		}

		walkin := models.Customer{
			ID:             walkinID,
			BusinessID:     bizID,
			Name:           "Cash Customer",
			NameNormalized: "cash customer",
			IsWalkin:       true,
			BalancePaise:   0,
			CreatedVia:     "system",
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		if _, err := r.db.Collection("customers").InsertOne(sc, walkin); err != nil {
			return nil, err
		}
		return nil, nil
	})
	if err != nil {
		return nil, err
	}

	return r.BusinessByID(ctx, bizID)
}
