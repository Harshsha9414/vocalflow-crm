package stt

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDeepgramTranscribe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Token test-key" {
			t.Errorf("authorization: %q", r.Header.Get("Authorization"))
		}
		if r.URL.Query().Get("model") != "nova-3" {
			t.Errorf("model: %q", r.URL.Query().Get("model"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": map[string]any{
				"channels": []any{map[string]any{
					"alternatives": []any{map[string]any{
						"transcript": "Add customer Sham 9876543210.",
						"confidence": 0.97,
						"languages":  []string{"en"},
					}},
				}},
			},
		})
	}))
	defer srv.Close()

	d := NewDeepgram("test-key", "nova-3")
	d.baseURL = srv.URL
	res, err := d.Transcribe(context.Background(), Request{
		PCM:        make([]int16, 3200),
		SampleRate: 16000,
		Language:   LanguageEnglish,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "Add customer Sham 9876543210." {
		t.Fatalf("text: %q", res.Text)
	}
	if res.Confidence != 0.97 {
		t.Fatalf("confidence: %v", res.Confidence)
	}
}

func TestDeepgramAuthError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"err_code":"INVALID_AUTH"}`))
	}))
	defer srv.Close()

	d := NewDeepgram("bad-key", "nova-3")
	d.baseURL = srv.URL
	_, err := d.Transcribe(context.Background(), Request{
		PCM:        make([]int16, 3200),
		SampleRate: 16000,
		Language:   LanguageEnglish,
	})
	if !errors.Is(err, ErrAuth) {
		t.Fatalf("want ErrAuth, got %v", err)
	}
	if err := d.Validate(context.Background()); !errors.Is(err, ErrAuth) {
		t.Fatalf("validate: want ErrAuth, got %v", err)
	}
}

type stubTranscriber struct {
	result Result
	err    error
	calls  int
}

func (s *stubTranscriber) Transcribe(context.Context, Request) (Result, error) {
	s.calls++
	return s.result, s.err
}
func (s *stubTranscriber) Close() {}

func TestFallbackUsesLocalAfterRemoteFailure(t *testing.T) {
	primary := &stubTranscriber{err: ErrAuth}
	local := &stubTranscriber{result: Result{Text: "hello", Language: "en"}}
	f := &Fallback{Primary: primary, Secondary: local}
	res, err := f.Transcribe(context.Background(), Request{Language: LanguageEnglish})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "hello" {
		t.Fatalf("text: %q", res.Text)
	}
	if primary.calls != 1 || local.calls != 1 {
		t.Fatalf("calls primary=%d local=%d", primary.calls, local.calls)
	}
}

func TestFallbackDoesNotHideNoSpeech(t *testing.T) {
	primary := &stubTranscriber{err: ErrNoSpeech}
	local := &stubTranscriber{result: Result{Text: "should not be used", Language: "en"}}
	f := &Fallback{Primary: primary, Secondary: local}
	_, err := f.Transcribe(context.Background(), Request{Language: LanguageEnglish})
	if !errors.Is(err, ErrNoSpeech) {
		t.Fatalf("want ErrNoSpeech, got %v", err)
	}
	if local.calls != 0 {
		t.Fatalf("local should not be called")
	}
}
