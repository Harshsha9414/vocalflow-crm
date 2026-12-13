package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/bson/primitive"

	"vocalflow/api/internal/voiceauth"
)

type fakeVoiceAuth struct {
	enrollErr   error
	enrollRes   voiceauth.EnrollResult
	deleteErr   error
	enrollUID   string
	enrollFile  string
	enrollBytes []byte
	deleteUID   string
}

func (f *fakeVoiceAuth) Enroll(_ context.Context, userID string, audio []byte, filename string) (voiceauth.EnrollResult, error) {
	f.enrollUID = userID
	f.enrollFile = filename
	f.enrollBytes = audio
	if f.enrollErr != nil {
		return voiceauth.EnrollResult{}, f.enrollErr
	}
	if f.enrollRes.UserID == "" {
		return voiceauth.EnrollResult{Status: "enrolled", UserID: userID, ChunksAveraged: 3}, nil
	}
	return f.enrollRes, nil
}

func (f *fakeVoiceAuth) Delete(_ context.Context, userID string) error {
	f.deleteUID = userID
	return f.deleteErr
}

func voiceTestHandlers(fake voiceAuthClient) *Handlers {
	return &Handlers{
		voiceAuth: fake,
		log:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func voiceEnrollRequest(t *testing.T, uid primitive.ObjectID, withFile bool, extraFields map[string]string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range extraFields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if withFile {
		fw, err := mw.CreateFormFile("audio", "recording.webm")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write([]byte("ten-seconds-of-voice")); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/me/voice/enroll", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req.WithContext(contextWithUserID(req.Context(), uid.Hex()))
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) (string, string) {
	t.Helper()
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error body %q: %v", rec.Body.String(), err)
	}
	return body.Error.Code, body.Error.Message
}

func TestEnrollVoiceUnavailableWhenNotConfigured(t *testing.T) {
	h := voiceTestHandlers(nil)
	uid := primitive.NewObjectID()
	rec := httptest.NewRecorder()
	h.enrollVoice(rec, voiceEnrollRequest(t, uid, true, nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503; body=%s", rec.Code, rec.Body)
	}
	if code, _ := errorCode(t, rec); code != "VOICE_UNAVAILABLE" {
		t.Fatalf("code = %q", code)
	}
}

func TestEnrollVoiceMissingFile(t *testing.T) {
	h := voiceTestHandlers(&fakeVoiceAuth{})
	uid := primitive.NewObjectID()
	rec := httptest.NewRecorder()
	h.enrollVoice(rec, voiceEnrollRequest(t, uid, false, nil))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422; body=%s", rec.Code, rec.Body)
	}
}

func TestEnrollVoiceServiceDetailOn400(t *testing.T) {
	fake := &fakeVoiceAuth{enrollErr: &voiceauth.Error{
		Err: voiceauth.ErrTooShort, Status: 400,
		Detail: "Enrollment speech too short (< 2.0s active speech).",
	}}
	h := voiceTestHandlers(fake)
	uid := primitive.NewObjectID()
	rec := httptest.NewRecorder()
	h.enrollVoice(rec, voiceEnrollRequest(t, uid, true, nil))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422; body=%s", rec.Code, rec.Body)
	}
	code, msg := errorCode(t, rec)
	if code != "VOICE_ENROLLMENT_REJECTED" || !strings.Contains(msg, "2.0s") {
		t.Fatalf("error = %q %q", code, msg)
	}
	if fake.enrollUID != uid.Hex() {
		t.Fatalf("service user_id = %q, want the authenticated %q", fake.enrollUID, uid.Hex())
	}
	if fake.enrollFile != "enrollment.webm" {
		t.Fatalf("forwarded filename = %q, want enrollment.webm", fake.enrollFile)
	}
}

func TestEnrollVoiceServiceDownIs503(t *testing.T) {
	fake := &fakeVoiceAuth{enrollErr: &voiceauth.Error{Err: voiceauth.ErrUnavailable, Status: 500}}
	h := voiceTestHandlers(fake)
	uid := primitive.NewObjectID()
	rec := httptest.NewRecorder()
	h.enrollVoice(rec, voiceEnrollRequest(t, uid, true, nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503; body=%s", rec.Code, rec.Body)
	}
	if code, _ := errorCode(t, rec); code != "VOICE_UNAVAILABLE" {
		t.Fatalf("code = %q", code)
	}
}

func TestEnrollVoiceUsesAuthenticatedUserID(t *testing.T) {
	// A forged user_id in the body must never reach the service.
	fake := &fakeVoiceAuth{enrollErr: &voiceauth.Error{Err: voiceauth.ErrUnavailable, Status: 503}}
	h := voiceTestHandlers(fake)
	uid := primitive.NewObjectID()
	attacker := primitive.NewObjectID().Hex()
	rec := httptest.NewRecorder()
	h.enrollVoice(rec, voiceEnrollRequest(t, uid, true, map[string]string{"user_id": attacker}))
	if fake.enrollUID != uid.Hex() {
		t.Fatalf("service user_id = %q, want authenticated %q (body sent %q)", fake.enrollUID, uid.Hex(), attacker)
	}
}

func TestVoiceEnrollRateLimit(t *testing.T) {
	h := voiceTestHandlers(&fakeVoiceAuth{})
	uid := "user-rate"
	for i := 0; i < voiceEnrollRateLimit; i++ {
		if !h.allowVoiceEnroll(uid) {
			t.Fatalf("attempt %d should be allowed", i+1)
		}
	}
	if h.allowVoiceEnroll(uid) {
		t.Fatal("attempt beyond the hourly limit was allowed")
	}
	if !h.allowVoiceEnroll("another-user") {
		t.Fatal("rate limit leaked across users")
	}
}

func TestMetaReportsVoiceVerificationAvailability(t *testing.T) {
	off := voiceTestHandlers(nil)
	rec := httptest.NewRecorder()
	off.meta(rec, httptest.NewRequest(http.MethodGet, "/v1/meta", nil))
	var body struct {
		VoiceVerification struct {
			Available bool `json:"available"`
		} `json:"voice_verification"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("meta decode: %v", err)
	}
	if body.VoiceVerification.Available {
		t.Fatal("meta reported voice verification available with no client")
	}

	on := voiceTestHandlers(&fakeVoiceAuth{})
	rec = httptest.NewRecorder()
	on.meta(rec, httptest.NewRequest(http.MethodGet, "/v1/meta", nil))
	body.VoiceVerification.Available = false
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("meta decode: %v", err)
	}
	if !body.VoiceVerification.Available {
		t.Fatal("meta did not report voice verification available with a client")
	}
}
