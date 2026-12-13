package voiceauth_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"vocalflow/api/internal/voiceauth"
)

type captured struct {
	method      string
	path        string
	apiKey      string
	contentType string
	fields      map[string]string
	fileField   string
	filename    string
	file        []byte
}

func readMultipart(t *testing.T, r *http.Request) captured {
	t.Helper()
	cap := captured{method: r.Method, path: r.URL.Path, apiKey: r.Header.Get("X-API-Key")}
	cap.contentType = r.Header.Get("Content-Type")
	mt, params, err := mime.ParseMediaType(cap.contentType)
	if err != nil || !strings.HasPrefix(mt, "multipart/") {
		return cap
	}
	mr := multipart.NewReader(r.Body, params["boundary"])
	cap.fields = map[string]string{}
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("multipart part: %v", err)
		}
		data, _ := io.ReadAll(part)
		if part.FileName() != "" {
			cap.fileField = part.FormName()
			cap.filename = part.FileName()
			cap.file = data
		} else {
			cap.fields[part.FormName()] = string(data)
		}
	}
	return cap
}

func server(t *testing.T, status int, body string, got *captured) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got != nil {
			*got = readMultipart(t, r)
		} else {
			_, _ = io.Copy(io.Discard, r.Body)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestEnrollMultipartAndKey(t *testing.T) {
	var got captured
	srv := server(t, http.StatusOK, `{"status":"enrolled","user_id":"usr_1","chunks_averaged":4}`, &got)
	c := voiceauth.New(srv.URL, "sekret", 0, 2*time.Second)

	res, err := c.Enroll(context.Background(), "usr_1", []byte("fake-webm-bytes"), "recording.webm")
	if err != nil {
		t.Fatalf("enroll: %v", err)
	}
	if res.UserID != "usr_1" || res.ChunksAveraged != 4 {
		t.Fatalf("result = %+v", res)
	}
	if got.path != "/enroll" || got.apiKey != "sekret" {
		t.Fatalf("request = %+v", got)
	}
	if got.fields["user_id"] != "usr_1" {
		t.Fatalf("user_id field = %q", got.fields["user_id"])
	}
	if got.fileField != "audios" || got.filename != "recording.webm" {
		t.Fatalf("file = %q %q, want audios/recording.webm", got.fileField, got.filename)
	}
	if !bytes.Equal(got.file, []byte("fake-webm-bytes")) {
		t.Fatalf("file bytes = %q", got.file)
	}
}

func TestVerifyWAVAndThreshold(t *testing.T) {
	var got captured
	srv := server(t, http.StatusOK,
		`{"verified":true,"action_allowed":true,"similarity_score":0.6842,"threshold_used":0.61,"user_id":"usr_1"}`, &got)
	c := voiceauth.New(srv.URL, "sekret", 0.61, 2*time.Second)

	pcm := make([]byte, 3200) // 100 ms of 16 kHz PCM16
	res, err := c.Verify(context.Background(), "usr_1", pcm)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if !res.Verified || !res.ActionAllowed || res.SimilarityScore != 0.6842 {
		t.Fatalf("result = %+v", res)
	}
	if got.fileField != "audio" || got.filename != "utterance.wav" {
		t.Fatalf("file = %q %q", got.fileField, got.filename)
	}
	if got.fields["threshold"] != "0.61" {
		t.Fatalf("threshold field = %q", got.fields["threshold"])
	}
	wav := got.file
	if len(wav) != 44+len(pcm) || string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		t.Fatalf("wav header = %q len %d", wav[:12], len(wav))
	}
	if got := binary.LittleEndian.Uint16(wav[22:24]); got != 1 {
		t.Fatalf("channels = %d, want mono", got)
	}
	if got := binary.LittleEndian.Uint32(wav[24:28]); got != 16000 {
		t.Fatalf("sample rate = %d", got)
	}
	if got := binary.LittleEndian.Uint32(wav[40:44]); got != uint32(len(pcm)) {
		t.Fatalf("data size = %d", got)
	}
}

func TestVerifyOmitsThresholdWhenUnset(t *testing.T) {
	var got captured
	srv := server(t, http.StatusOK, `{"verified":false,"action_allowed":false,"similarity_score":0.2,"threshold_used":0.51,"user_id":"u"}`, &got)
	c := voiceauth.New(srv.URL, "k", 0, 2*time.Second)

	res, err := c.Verify(context.Background(), "u", make([]byte, 100))
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if res.ActionAllowed {
		t.Fatal("mismatch reported allowed")
	}
	if _, present := got.fields["threshold"]; present {
		t.Fatalf("threshold field sent when unset: %v", got.fields)
	}
}

func TestVerifyErrorMapping(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"too short", 400, `{"detail":"Speak for at least 2 seconds to verify."}`, voiceauth.ErrTooShort},
		{"invalid audio", 400, `{"detail":"Audio decoding failed: bogus"}`, voiceauth.ErrInvalidAudio},
		{"not enrolled", 404, `{"detail":"User voiceprint not found"}`, voiceauth.ErrNotEnrolled},
		{"unauthorized", 401, `{"detail":"Invalid or missing X-API-Key"}`, voiceauth.ErrUnauthorized},
		{"server error", 500, `{"detail":"boom"}`, voiceauth.ErrUnavailable},
		{"malformed json", 200, `not json`, voiceauth.ErrUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := server(t, tc.status, tc.body, nil)
			c := voiceauth.New(srv.URL, "sekret-key", 0, 2*time.Second)
			_, err := c.Verify(context.Background(), "usr_1", make([]byte, 100))
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if strings.Contains(err.Error(), "sekret-key") {
				t.Fatalf("error leaked the API key: %v", err)
			}
		})
	}
}

func TestVerifyTimeoutIsUnavailable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	c := voiceauth.New(srv.URL, "k", 0, 30*time.Millisecond)
	_, err := c.Verify(context.Background(), "u", make([]byte, 100))
	if !errors.Is(err, voiceauth.ErrUnavailable) {
		t.Fatalf("err = %v, want unavailable", err)
	}
}

func TestEnrollTooShortDetail(t *testing.T) {
	srv := server(t, 400, `{"detail":"Enrollment speech too short (< 2.0s active speech)."}`, nil)
	c := voiceauth.New(srv.URL, "k", 0, 2*time.Second)
	_, err := c.Enroll(context.Background(), "u", []byte("x"), "a.wav")
	if !errors.Is(err, voiceauth.ErrTooShort) {
		t.Fatalf("err = %v, want too short", err)
	}
	if got := voiceauth.DetailOf(err); !strings.Contains(got, "2.0s") {
		t.Fatalf("detail = %q", got)
	}
}

func TestDeleteNotFoundIsSuccess(t *testing.T) {
	for _, status := range []int{200, 404} {
		srv := server(t, status, `{}`, nil)
		c := voiceauth.New(srv.URL, "k", 0, 2*time.Second)
		if err := c.Delete(context.Background(), "usr_1"); err != nil {
			t.Fatalf("status %d: delete err = %v", status, err)
		}
	}
	srv := server(t, 401, `{"detail":"nope"}`, nil)
	c := voiceauth.New(srv.URL, "k", 0, 2*time.Second)
	if err := c.Delete(context.Background(), "usr_1"); !errors.Is(err, voiceauth.ErrUnauthorized) {
		t.Fatalf("err = %v, want unauthorized", err)
	}
}

func TestHealth(t *testing.T) {
	srv := server(t, 200, `{"status":"ok","model_loaded":true,"enrolled_users":12}`, nil)
	c := voiceauth.New(srv.URL, "", 0, 2*time.Second)
	h, err := c.Health(context.Background())
	if err != nil {
		t.Fatalf("health: %v", err)
	}
	if !h.ModelLoaded || h.EnrolledUsers != 12 {
		t.Fatalf("health = %+v", h)
	}
}
