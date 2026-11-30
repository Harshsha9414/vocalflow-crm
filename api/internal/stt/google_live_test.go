package stt

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// fakeLiveServer speaks just enough of the Live API to verify the client:
// setup handshake, audio chunks, one interim, then a final transcript.
func fakeLiveServer(t *testing.T, onSetup func(setup map[string]any)) (*httptest.Server, *[]string) {
	t.Helper()
	var mu sync.Mutex
	var audioChunks int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.RawQuery, "key=test-key") {
			t.Errorf("missing api key query param: %s", r.URL.RawQuery)
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("accept: %v", err)
			return
		}
		defer ws.Close(websocket.StatusNormalClosure, "")
		ctx := r.Context()

		// setup
		_, raw, err := ws.Read(ctx)
		if err != nil {
			t.Errorf("read setup: %v", err)
			return
		}
		var setup map[string]any
		if err := json.Unmarshal(raw, &setup); err != nil {
			t.Errorf("decode setup: %v", err)
			return
		}
		onSetup(setup)
		if err := ws.Write(ctx, websocket.MessageText, []byte(`{"setupComplete":{}}`)); err != nil {
			return
		}

		sentInterim := false
		for {
			_, raw, err := ws.Read(ctx)
			if err != nil {
				return
			}
			var msg map[string]any
			if err := json.Unmarshal(raw, &msg); err != nil {
				continue
			}
			ri, _ := msg["realtimeInput"].(map[string]any)
			if ri == nil {
				continue
			}
			if _, ok := ri["audioStreamEnd"]; ok {
				_ = ws.Write(ctx, websocket.MessageText, []byte(`{"serverContent":{"inputTranscription":{"text":"add gehu stock","languageCode":"hi-in"},"turnComplete":true}}`))
				return
			}
			if _, ok := ri["audio"]; ok {
				mu.Lock()
				audioChunks++
				n := audioChunks
				mu.Unlock()
				if n == 1 && !sentInterim {
					sentInterim = true
					_ = ws.Write(ctx, websocket.MessageText, []byte(`{"serverContent":{"interimInputTranscription":{"text":"add ge..."}}}`))
				}
			}
		}
	}))
	return srv, &[]string{}
}

func TestGoogleLiveTurn(t *testing.T) {
	var gotSetup map[string]any
	srv, _ := fakeLiveServer(t, func(s map[string]any) { gotSetup = s })
	defer srv.Close()

	g := NewGoogle("test-key", "gemini-3.5-transcribe-live")
	g.baseURL = strings.Replace(srv.URL, "http", "ws", 1)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	sess, err := g.DialLive(ctx, Request{PCM: make([]int16, 160), SampleRate: 16000, Keyterms: []string{"gehu", "stock"}})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer sess.Close()

	setup, _ := gotSetup["setup"].(map[string]any)
	if setup["model"] != "models/gemini-3.5-transcribe-live" {
		t.Fatalf("model = %v", setup["model"])
	}
	iat, _ := setup["inputAudioTranscription"].(map[string]any)
	if iat["mode"] != "VERBATIM" {
		t.Fatalf("mode = %v", iat["mode"])
	}
	if langs, _ := iat["languageCodes"].([]any); len(langs) != 0 {
		t.Fatalf("languageCodes should be empty for auto-detect, got %v", langs)
	}
	vocab, _ := iat["customVocabulary"].([]any)
	found := map[string]bool{}
	for _, v := range vocab {
		found[v.(string)] = true
	}
	if !found["gehu"] || !found["stock"] {
		t.Fatalf("keyterms missing: %v", vocab)
	}

	var interims []string
	var mu sync.Mutex
	sess.OnInterim(func(text string) {
		mu.Lock()
		interims = append(interims, text)
		mu.Unlock()
	})

	pcm := make([]int16, 3200)
	for i := range pcm {
		pcm[i] = int16(i % 100)
	}
	if err := sess.WritePCM(pcm); err != nil {
		t.Fatalf("write: %v", err)
	}
	res, err := sess.Finish()
	if err != nil {
		t.Fatalf("finish: %v", err)
	}
	if res.Text != "add gehu stock" {
		t.Fatalf("text = %q", res.Text)
	}
	if res.Provider != "google" {
		t.Fatalf("provider = %q", res.Provider)
	}
	if res.Language != LanguageHindi {
		t.Fatalf("language = %q (want hi from hi-in)", res.Language)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(interims) == 0 {
		t.Fatal("no interim transcripts received")
	}
}

func TestGoogleLiveDialFailure(t *testing.T) {
	// No server listening: dial must fail fast, not hang.
	g := NewGoogle("test-key", "gemini-3.5-transcribe-live")
	g.baseURL = "ws://127.0.0.1:1/nope"
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if _, err := g.DialLive(ctx, Request{}); err == nil {
		t.Fatal("expected dial error")
	}
}

func TestNormalizeLanguageCaseInsensitive(t *testing.T) {
	if NormalizeLanguage("hi-in") != LanguageHindi {
		t.Fatal("hi-in")
	}
	if NormalizeLanguage("en-IN") != LanguageEnglish {
		t.Fatal("en-IN")
	}
}
