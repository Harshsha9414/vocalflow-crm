package stt

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSarvamTranscribe(t *testing.T) {
	var gotModel, gotLang string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("api-subscription-key") != "test-key" {
			t.Errorf("api-subscription-key: %q", r.Header.Get("api-subscription-key"))
		}
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			t.Errorf("multipart: %v", err)
		}
		gotModel = r.FormValue("model")
		gotLang = r.FormValue("language_code")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"transcript":    "Shyam ka bill banao",
			"language_code": "hi-IN",
		})
	}))
	defer srv.Close()

	s := NewSarvam("test-key", "")
	s.baseURL = srv.URL

	res, err := s.Transcribe(context.Background(), Request{
		PCM:        make([]int16, 3200),
		SampleRate: 16000,
		Language:   LanguageHinglish,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "Shyam ka bill banao" {
		t.Fatalf("text: %q", res.Text)
	}
	if res.Language != LanguageHindi {
		t.Fatalf("language: %q", res.Language)
	}
	if res.Provider != "sarvam" {
		t.Fatalf("provider: %q", res.Provider)
	}
	if gotModel != DefaultSarvamModel {
		t.Fatalf("model: %q, want %q", gotModel, DefaultSarvamModel)
	}
	// Hinglish is auto-detected by asking Sarvam for "unknown".
	if gotLang != "unknown" {
		t.Fatalf("language_code: %q, want unknown", gotLang)
	}
}

func TestSarvamModelOverride(t *testing.T) {
	s := NewSarvam("k", "saaras:v3")
	if s.model != "saaras:v3" {
		t.Fatalf("model: %q", s.model)
	}
	s = NewSarvam("k", "")
	if s.model != DefaultSarvamModel {
		t.Fatalf("default model: %q", s.model)
	}
}

func TestSarvamLanguageMapping(t *testing.T) {
	cases := map[string]string{LanguageEnglish: "en-IN", LanguageHindi: "hi-IN", LanguageHinglish: "unknown"}
	for in, want := range cases {
		if got := sarvamLanguage(in); got != want {
			t.Fatalf("sarvamLanguage(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSarvamErrors(t *testing.T) {
	if _, err := NewSarvam("", "").Transcribe(context.Background(), Request{}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("empty key: %v", err)
	}
	if _, err := NewSarvam("k", "").Transcribe(context.Background(), Request{PCM: make([]int16, 10)}); !errors.Is(err, ErrNoSpeech) {
		t.Fatalf("short audio: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"detail":"Model 'saarika:v2' has been deprecated."}`))
	}))
	defer srv.Close()

	s := NewSarvam("k", "")
	s.baseURL = srv.URL
	_, err := s.Transcribe(context.Background(), Request{PCM: make([]int16, 3200), SampleRate: 16000})
	if err == nil || !strings.Contains(err.Error(), "deprecated") {
		t.Fatalf("provider detail should survive: %v", err)
	}
}

func TestDisabled(t *testing.T) {
	var d Disabled
	if _, err := d.Transcribe(context.Background(), Request{}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("want ErrUnavailable, got %v", err)
	}
	d.Close()
}
