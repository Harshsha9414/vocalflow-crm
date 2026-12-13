//go:build integration || live_smoke

package voiceeval

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"vocalflow/api/internal/stt"
	"vocalflow/api/internal/tts"
	"vocalflow/api/internal/voice"
)

// The gateway under test is the real one. Only the two network edges are
// replaced: a deterministic recogniser and a deterministic synthesiser. Every
// frame between them is the production contract.

const (
	sentinelFinal    = 0xBB
	oneHundredMillis = 3200 // bytes of 16 kHz PCM16
)

// scriptBook is the deterministic transcript source. The client sends the
// sentence index in byte 1 of the audio frame, so a 16-turn session can drive
// 16 different finals over one long-lived STT socket.
type scriptBook struct {
	mu    sync.Mutex
	lines []string
}

func (b *scriptBook) add(text string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lines = append(b.lines, text)
	return len(b.lines) - 1
}

func (b *scriptBook) get(i int) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if i < 0 || i >= len(b.lines) {
		return ""
	}
	return b.lines[i]
}

type fakeSTT struct {
	book  *scriptBook
	srv   *httptest.Server
	dials atomic.Int32
}

func newFakeSTT(t *testing.T, book *scriptBook) *fakeSTT {
	t.Helper()
	f := &fakeSTT{book: book}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer c.CloseNow()
		f.dials.Add(1)

		_ = writeJSON(c, map[string]any{
			"event":      "session.begin",
			"request_id": "voice-eval",
			"config":     map[string]any{"model": "saaras:v4", "language_code": "auto"},
		})

		for {
			typ, data, err := c.Read(r.Context())
			if err != nil {
				return
			}
			if typ != websocket.MessageText {
				continue
			}
			var msg struct {
				Event string `json:"event"`
				Audio string `json:"audio"`
			}
			if err := json.Unmarshal(data, &msg); err != nil {
				continue
			}
			switch msg.Event {
			case "config.update":
				_ = writeJSON(c, map[string]any{"event": "config.updated", "applied": []string{"prompt"}})
			case "end":
				return
			case "audio_input":
				raw, err := base64.StdEncoding.DecodeString(msg.Audio)
				if err != nil || len(raw) < 2 || raw[0] != sentinelFinal {
					continue
				}
				text := f.book.get(int(raw[1]))
				if text == "" {
					continue
				}
				_ = writeJSON(c, map[string]any{
					"event":               "transcript.final",
					"utterance_idx":       0,
					"text":                text,
					"language":            "hi-IN",
					"language_confidence": 0.99,
				})
			}
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeSTT) url() string { return wsURL(f.srv.URL) }

type fakeTTS struct {
	srv   *httptest.Server
	dials atomic.Int32
	delay atomic.Int64

	mu    sync.Mutex
	texts []string
}

func newFakeTTS(t *testing.T, delay time.Duration) *fakeTTS {
	t.Helper()
	f := &fakeTTS{}
	f.delay.Store(int64(delay))

	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer c.CloseNow()
		f.dials.Add(1)

		for {
			typ, data, err := c.Read(r.Context())
			if err != nil {
				return
			}
			if typ != websocket.MessageText {
				continue
			}
			var msg struct {
				Type string `json:"type"`
				Data struct {
					Text string `json:"text"`
				} `json:"data"`
			}
			if err := json.Unmarshal(data, &msg); err != nil {
				continue
			}
			switch msg.Type {
			case "text":
				f.mu.Lock()
				f.texts = append(f.texts, msg.Data.Text)
				f.mu.Unlock()
			case "flush":
				// Two short chunks, then a (configurable) wait before the
				// completion event. The wait keeps the turn "speaking" long
				// enough for a barge-in to arrive mid-sentence.
				for i := 0; i < 2; i++ {
					_ = writeJSON(c, map[string]any{
						"type": "audio",
						"data": map[string]any{
							"audio":        base64.StdEncoding.EncodeToString(make([]byte, oneHundredMillis)),
							"content_type": "audio/pcm",
						},
					})
				}
				time.Sleep(time.Duration(f.delay.Load()))
				_ = writeJSON(c, map[string]any{
					"type": "event",
					"data": map[string]any{"event_type": "final"},
				})
			}
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeTTS) setDelay(d time.Duration) { f.delay.Store(int64(d)) }
func (f *fakeTTS) url() string              { return wsURL(f.srv.URL) }

func wsURL(httpURL string) string {
	return "ws" + strings.TrimPrefix(httpURL, "http")
}

func writeJSON(c *websocket.Conn, v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return c.Write(ctx, websocket.MessageText, payload)
}

// harness is one browser-shaped client on one gateway session.
type harness struct {
	t         *testing.T
	f         *fixture
	sessionID string
	client    *websocket.Conn
	msgs      chan map[string]any
	srv       *httptest.Server
	stt       *fakeSTT
	tts       *fakeTTS
	stop      context.CancelFunc
	closeOnce sync.Once
}

func (f *fixture) openHarness(t *testing.T, sessionID string) *harness {
	t.Helper()

	fstt := newFakeSTT(t, f.book)
	ftts := newFakeTTS(t, 40*time.Millisecond)
	echoGate := false

	gw := &voice.Gateway{
		Manager: f.mgr,
		STT: stt.NewSarvamLive("test-key", "", stt.SarvamLiveConfig{
			URL:         fstt.url(),
			Endpointing: "vad",
		}),
		TTS:         tts.NewClientWithURL("test-key", "", ftts.url()),
		Reply:       f.brain,
		Log:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		FinalGap:    40 * time.Millisecond,
		BargeInTail: 50 * time.Millisecond,
		EchoGate:    &echoGate,
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		_ = gw.Serve(r.Context(), c, voice.SessionInfo{
			SessionID:  sessionID,
			BusinessID: f.bizID.Hex(),
			UserID:     f.userID.Hex(),
			Language:   "hinglish",
		})
	}))

	readCtx, stop := context.WithCancel(context.Background())
	dialCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(dialCtx, wsURL(srv.URL), nil)
	if err != nil {
		srv.Close()
		stop()
		t.Fatalf("dial gateway: %v", err)
	}

	msgs := make(chan map[string]any, 128)
	go func() {
		defer close(msgs)
		for {
			_, data, err := c.Read(readCtx)
			if err != nil {
				return
			}
			var m map[string]any
			if json.Unmarshal(data, &m) == nil {
				select {
				case msgs <- m:
				case <-readCtx.Done():
					return
				}
			}
		}
	}()

	h := &harness{
		t: t, f: f, sessionID: sessionID,
		client: c, msgs: msgs, srv: srv, stt: fstt, tts: ftts, stop: stop,
	}
	t.Cleanup(h.close)
	if ready := h.readUntil("ready", 2*time.Second); ready["session_id"] != sessionID {
		t.Fatalf("ready session = %v, want %s", ready["session_id"], sessionID)
	}
	return h
}

func (h *harness) close() {
	h.closeOnce.Do(func() {
		h.client.CloseNow()
		h.stop()
		h.srv.Close()
	})
}

func (h *harness) readUntil(want string, timeout time.Duration) map[string]any {
	h.t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case msg, ok := <-h.msgs:
			if !ok {
				h.t.Fatalf("gateway closed the socket while waiting for %q", want)
			}
			if msg["type"] == "error" {
				h.t.Fatalf("gateway error while waiting for %q: %v", want, msg)
			}
			if msg["type"] == want {
				return msg
			}
		case <-deadline:
			h.t.Fatalf("did not receive %q within %s", want, timeout)
		}
	}
}

// read returns the next frame, or nil when the deadline passes.
func (h *harness) read(deadline time.Time) map[string]any {
	h.t.Helper()
	wait := time.Until(deadline)
	if wait <= 0 {
		return nil
	}
	select {
	case msg, ok := <-h.msgs:
		if !ok {
			return nil
		}
		return msg
	case <-time.After(wait):
		return nil
	}
}

func (h *harness) sendTurn(idx int) {
	h.t.Helper()
	buf := make([]byte, oneHundredMillis)
	buf[0] = sentinelFinal
	buf[1] = byte(idx)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := h.client.Write(ctx, websocket.MessageBinary, buf); err != nil {
		h.t.Fatalf("write audio: %v", err)
	}
}

func (h *harness) sendJSON(v any) {
	h.t.Helper()
	if err := writeJSON(h.client, v); err != nil {
		h.t.Fatalf("write frame: %v", err)
	}
}

// turn drives one complete audio turn and returns the settled state.
func (h *harness) turn(idx int) voice.State {
	h.t.Helper()
	h.sendTurn(idx)
	h.readUntil("final", 5*time.Second)
	h.readUntil("idle", 10*time.Second)
	if n := h.f.chat.pending(); n != 0 {
		h.t.Fatalf("turn %d left %d scripted chat response(s) unconsumed", idx, n)
	}
	return h.settled()
}

// settled waits for the turn's base to be released by Settle or Rollback.
func (h *harness) settled() voice.State {
	h.t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st, err := h.f.mgr.Resume(context.Background(), h.sessionID)
		if err != nil {
			h.t.Fatalf("resume session: %v", err)
		}
		if st.Base == nil {
			return st
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.t.Fatalf("turn on %s did not settle", h.sessionID)
	return voice.State{}
}
