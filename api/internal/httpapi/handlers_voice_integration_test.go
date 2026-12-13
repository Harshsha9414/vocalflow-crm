//go:build integration

package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"vocalflow/api/internal/models"
	"vocalflow/api/internal/repo"
	"vocalflow/api/internal/voiceauth"
)

// Enroll/disable against a real Mongo: the flag lands on the user, the audit
// row is written, and a failed remote delete still turns the lock off.
// Run with: go test -tags integration ./internal/httpapi/ -run TestVoiceEnrollDisableIntegration
// (MONGO_URI defaults to the compose replica set host name).
func TestVoiceEnrollDisableIntegration(t *testing.T) {
	uri := os.Getenv("MONGO_URI")
	if uri == "" {
		uri = "mongodb://mongo:27017/?replicaSet=rs0"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri))
	if err != nil {
		t.Skipf("mongo unavailable: %v", err)
	}
	defer client.Disconnect(ctx)
	if err := client.Ping(ctx, nil); err != nil {
		t.Skipf("mongo ping: %v", err)
	}

	dbName := "vf_voice_" + primitive.NewObjectID().Hex()
	db := client.Database(dbName)
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = db.Drop(c)
	})

	bizID := primitive.NewObjectID()
	uid := primitive.NewObjectID()
	now := time.Now().UTC()
	rp := repo.New(db)
	if err := rp.CreateUser(ctx, &models.User{
		ID: uid, Email: "voice@test.local", PasswordHash: "x", Name: "Voice Tester",
		BusinessID: &bizID, CreatedAt: now,
	}); err != nil {
		t.Fatalf("create user: %v", err)
	}
	if _, err := db.Collection("businesses").InsertOne(ctx, models.Business{
		ID: bizID, Name: "Voice Shop", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("create business: %v", err)
	}

	fake := &fakeVoiceAuth{}
	handler := &Handlers{
		voiceAuth: fake,
		repo:      rp,
		log:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	}

	// Enroll succeeds and flips the flag.
	rec := httptest.NewRecorder()
	handler.enrollVoice(rec, voiceEnrollRequest(t, uid, true, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("enroll status = %d body=%s", rec.Code, rec.Body)
	}
	var enrollBody struct {
		Enabled        bool      `json:"enabled"`
		EnrolledAt     time.Time `json:"enrolled_at"`
		ChunksAveraged int       `json:"chunks_averaged"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &enrollBody); err != nil {
		t.Fatalf("enroll body: %v", err)
	}
	if !enrollBody.Enabled || enrollBody.ChunksAveraged != 3 {
		t.Fatalf("enroll body = %+v", enrollBody)
	}
	user, err := rp.UserByID(ctx, uid)
	if err != nil {
		t.Fatalf("reload user: %v", err)
	}
	if !user.VoiceVerificationEnabled || user.VoiceEnrolledAt == nil {
		t.Fatalf("user after enroll = %+v", user)
	}
	var audits []models.AuditEvent
	cur, err := db.Collection("audit_log").Find(ctx, bson.M{"user_id": uid, "action": "voice.enroll"})
	if err != nil {
		t.Fatalf("find audit: %v", err)
	}
	defer cur.Close(ctx)
	if err := cur.All(ctx, &audits); err != nil {
		t.Fatalf("decode audit: %v", err)
	}
	if len(audits) != 1 {
		t.Fatalf("voice.enroll audits = %d, want 1", len(audits))
	}

	// Disable with a failing remote delete still turns the lock off locally.
	fake.deleteErr = &voiceauth.Error{Err: voiceauth.ErrUnavailable, Status: 503}
	req := httptest.NewRequest(http.MethodDelete, "/v1/me/voice", nil)
	req = req.WithContext(contextWithUserID(req.Context(), uid.Hex()))
	rec = httptest.NewRecorder()
	handler.disableVoice(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable status = %d body=%s", rec.Code, rec.Body)
	}
	var disableBody struct {
		Enabled           bool   `json:"enabled"`
		VoiceprintDeleted bool   `json:"voiceprint_deleted"`
		Warning           string `json:"warning"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &disableBody); err != nil {
		t.Fatalf("disable body: %v", err)
	}
	if disableBody.Enabled || disableBody.VoiceprintDeleted || disableBody.Warning == "" {
		t.Fatalf("disable body = %+v", disableBody)
	}
	user, err = rp.UserByID(ctx, uid)
	if err != nil {
		t.Fatalf("reload user: %v", err)
	}
	if user.VoiceVerificationEnabled || user.VoiceEnrolledAt != nil {
		t.Fatalf("user after disable = %+v", user)
	}
	if fake.deleteUID != uid.Hex() {
		t.Fatalf("delete user_id = %q, want %q", fake.deleteUID, uid.Hex())
	}

	// /v1/me exposes the flag.
	payload, err := handler.mePayload(ctx, uid)
	if err != nil {
		t.Fatalf("mePayload: %v", err)
	}
	if payload.User.VoiceVerificationEnabled {
		t.Fatal("mePayload still reports the lock on after disable")
	}
}
