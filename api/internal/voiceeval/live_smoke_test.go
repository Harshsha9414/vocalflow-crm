//go:build live_smoke

package voiceeval

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"go.mongodb.org/mongo-driver/bson"

	"vocalflow/api/internal/brain"
	"vocalflow/api/internal/stt"
	"vocalflow/api/internal/tts"
	"vocalflow/api/internal/voice"
)

// TestLiveSmoke is the opt-in vendor check. It uses real Sarvam streaming STT,
// real Sarvam TTS (both for the owner's utterance and the assistant's reply),
// real Groq tool calling and a real MongoDB. It is intentionally excluded from
// make check; run it with `make voice-live-smoke` while the compose stack is up.
//
// The owner's audio is synthesized by Sarvam rather than recorded, so the whole
// loop is live without needing a microphone in CI.
func TestLiveSmoke(t *testing.T) {
	key := strings.TrimSpace(os.Getenv("SARVAM_API_KEY"))
	if key == "" {
		t.Skip("live smoke: SARVAM_API_KEY is not set")
	}
	chat := brain.NewGroqChatFromEnv()
	if !chat.Available() {
		t.Skip("live smoke: GROQ_API_KEY / LLM_API_KEY is not set")
	}

	f := newFixture(t)
	f.brain.Chat = loggingChat{inner: chat, t: t}
	f.brain.MaxSteps = 6

	// The synthesised voice is transcribed as "Shaam"; align the fixture with
	// what the recogniser actually returns so the live test is not fighting STT.
	if _, err := f.db.Collection("customers").UpdateOne(context.Background(),
		bson.M{"_id": f.custID},
		bson.M{"$set": bson.M{"name": "Shaam", "name_normalized": "shaam"}},
	); err != nil {
		t.Fatalf("rename live customer: %v", err)
	}

	h := f.openLive(t, key)
	defer h.close()

	owner := tts.NewClient(key, os.Getenv("SARVAM_TTS_MODEL"))
	say := func(text string) []byte {
		t.Helper()
		return synthesize(t, owner, text)
	}

	// --- 1. Multi-item Hinglish invoice, spoken readback, voice commit ------
	h.turn(say("Shaam ke liye naya bill banao"))

	// Real models occasionally answer a long item sentence without calling the
	// tool. Retry once; the assertion below is still a real multi-line commit.
	itemCommand := "10 packet biscuits 30 rupaye packet aur 5 packet biscuits 40 rupaye packet, dono bill me daalo"
	for attempt := 0; attempt < 2; attempt++ {
		if len(h.settled().Draft.Lines) > 0 {
			break
		}
		f.resetDraft(t, "ses-live-smoke")
		h.turn(say(itemCommand))
	}
	state := h.settled()
	if len(state.Draft.Lines) == 0 {
		t.Fatalf("live invoice: model did not add any line: %+v", state.Draft)
	}
	if state.Pending == nil {
		// Some models finalize only when told; others finalize as soon as the
		// last item is in. Accept either, but require a gate before "haan".
		h.turn(say("bas bill pakka karo"))
		state = h.settled()
	}
	if state.Pending == nil {
		t.Fatalf("live invoice: expected an open confirmation after finalize, got %+v", state.Draft)
	}
	h.turn(say("haan"))

	invs := f.invoices(t)
	if len(invs) != 1 {
		t.Fatalf("live invoice: invoices = %d, want 1", len(invs))
	}
	if len(invs[0].Lines) < 2 {
		t.Fatalf("live invoice: lines = %d, want a multi-item bill: %+v", len(invs[0].Lines), invs[0].Lines)
	}
	if invs[0].TotalPaise <= 0 {
		t.Fatalf("live invoice: total = %d", invs[0].TotalPaise)
	}
	t.Logf("live invoice committed: %s, %d lines, %d paise", invs[0].Number, len(invs[0].Lines), invs[0].TotalPaise)

	// --- 2. Read query: spoken answer + real Mongo read latency -------------
	beforeAudio := h.audio.Load()
	h.turn(say("Shaam ka kitna baaki hai"))
	if h.audio.Load() == beforeAudio {
		t.Fatal("live read query: no reply audio arrived")
	}
	readStart := time.Now()
	if _, err := f.rp.OutstandingInvoices(context.Background(), f.bizID, f.custID); err != nil {
		t.Fatalf("live read query: %v", err)
	}
	if readLatency := time.Since(readStart); readLatency >= 200*time.Millisecond {
		t.Fatalf("live read query: Mongo read took %s, budget is 200ms", readLatency)
	} else {
		t.Logf("live read query: MongoDB read %s", readLatency.Round(time.Microsecond))
	}

	// --- 3. Barge-in mid-reply with a draft to roll back ---------------------
	// The draft is seeded deterministically: this scenario verifies the transport
	// and rollback, not the model's willingness to add a line.
	f.seedBillDraft(t, "ses-live-smoke")
	base := h.settled()
	if base.Pending != nil || len(base.Draft.Lines) == 0 {
		t.Fatalf("live barge-in setup: pending=%v lines=%d", base.Pending != nil, len(base.Draft.Lines))
	}

	h.sendPCM(say("Shaam ka kitna baaki hai"))
	speaking := h.readUntil("speaking", 90*time.Second)
	seq, _ := speaking["turn_seq"].(float64)
	h.sendJSON(map[string]any{"type": "barge_in"})

	flush := h.readUntil("flush_audio", 10*time.Second)
	if got, _ := flush["turn_seq"].(float64); got != seq {
		t.Fatalf("live barge-in: flush turn_seq = %v, want %v", flush["turn_seq"], seq)
	}
	interrupted := h.readUntil("interrupted", 10*time.Second)
	if got, _ := interrupted["turn_seq"].(float64); got != seq {
		t.Fatalf("live barge-in: interrupted turn_seq = %v, want %v", interrupted["turn_seq"], seq)
	}

	// No audio from the abandoned turn may arrive after the interruption.
	deadline := time.Now().Add(600 * time.Millisecond)
	for time.Now().Before(deadline) {
		msg := h.read(deadline)
		if msg == nil {
			break
		}
		if msg["type"] == "audio" {
			if got, _ := msg["turn_seq"].(float64); got <= seq {
				t.Fatalf("live barge-in: stale audio turn_seq=%v after interrupted=%v", msg["turn_seq"], seq)
			}
		}
	}

	rolled := h.settled()
	t.Logf("live barge-in: base lines=%d, after rollback lines=%d", len(base.Draft.Lines), len(rolled.Draft.Lines))
	if !reflect.DeepEqual(rolled.Draft, base.Draft) || rolled.Pending != nil {
		t.Fatalf("live barge-in rollback:\n got: %+v (pending=%v)\nwant: %+v",
			rolled.Draft, rolled.Pending != nil, base.Draft)
	}

	// --- Runtime counters ---------------------------------------------------
	stats := h.gw.Stats()
	if stats["turns_completed"] < 1 {
		t.Fatalf("stats: turns_completed = %d", stats["turns_completed"])
	}
	if stats["turns_barge_in"] < 1 {
		t.Fatalf("stats: turns_barge_in = %d", stats["turns_barge_in"])
	}
	if stats["active_sessions"] != 1 {
		t.Fatalf("stats: active_sessions = %d, want 1", stats["active_sessions"])
	}
	t.Logf("live stats: %v", stats)
}

// liveHarness is a browser-shaped client against the real gateway.
type liveHarness struct {
	t      *testing.T
	f      *fixture
	gw     *voice.Gateway
	client *websocket.Conn
	msgs   chan map[string]any
	srv    *httptest.Server
	stop   context.CancelFunc
	audio  atomic.Int64

	mu        sync.Mutex
	lastFinal string

	closeOnce sync.Once
}

func (f *fixture) openLive(t *testing.T, key string) *liveHarness {
	t.Helper()
	echoGate := false
	gw := &voice.Gateway{
		Manager: f.mgr,
		STT: stt.NewSarvamLive(key, os.Getenv("SARVAM_MODEL"), stt.SarvamLiveConfig{
			Mode:      "codemix",
			SilenceMS: 500,
		}),
		TTS:         tts.NewClient(key, os.Getenv("SARVAM_TTS_MODEL")),
		Reply:       f.brain,
		Log:         testLogger(t),
		FinalGap:    700 * time.Millisecond,
		BargeInTail: 150 * time.Millisecond,
		EchoGate:    &echoGate,
		Metrics:     voice.NewMetrics(),
	}

	sessionID := "ses-live-smoke"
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
	dialCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(dialCtx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		srv.Close()
		stop()
		t.Fatalf("live dial: %v", err)
	}
	c.SetReadLimit(8 << 20)

	msgs := make(chan map[string]any, 256)
	h := &liveHarness{t: t, f: f, gw: gw, client: c, msgs: msgs, srv: srv, stop: stop}
	go func() {
		defer close(msgs)
		for {
			_, data, err := c.Read(readCtx)
			if err != nil {
				return
			}
			var m map[string]any
			if json.Unmarshal(data, &m) != nil {
				continue
			}
			if m["type"] == "audio" {
				h.audio.Add(1)
			}
			if m["type"] == "final" {
				if text, ok := m["text"].(string); ok {
					h.mu.Lock()
					h.lastFinal = text
					h.mu.Unlock()
				}
			}
			select {
			case msgs <- m:
			case <-readCtx.Done():
				return
			}
		}
	}()
	t.Cleanup(h.close)
	if ready := h.readUntil("ready", 10*time.Second); ready["session_id"] != sessionID {
		t.Fatalf("live ready session = %v", ready["session_id"])
	}
	return h
}

func (h *liveHarness) close() {
	h.closeOnce.Do(func() {
		h.client.CloseNow()
		h.stop()
		h.srv.Close()
	})
}

func (h *liveHarness) sendJSON(v any) {
	h.t.Helper()
	if err := writeJSON(h.client, v); err != nil {
		h.t.Fatalf("live write: %v", err)
	}
}

func (h *liveHarness) sendPCM(pcm []byte) {
	h.t.Helper()
	const chunk = 3200
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for i := 0; i < len(pcm); i += chunk {
		end := i + chunk
		if end > len(pcm) {
			end = len(pcm)
		}
		if err := h.client.Write(ctx, websocket.MessageBinary, pcm[i:end]); err != nil {
			h.t.Fatalf("live audio write: %v", err)
		}
	}
	// VAD endpointing needs real silence after the synthetic utterance.
	silence := make([]byte, chunk)
	for i := 0; i < 16; i++ {
		if err := h.client.Write(ctx, websocket.MessageBinary, silence); err != nil {
			h.t.Fatalf("live silence write: %v", err)
		}
	}
}

// turn sends one synthesized utterance and waits for the spoken reply to finish.
// A live model can emit a malformed tool call; the gateway rolls that turn back,
// so one clean retry is safe and keeps the suite about the pipeline, not a
// transient vendor decode error.
func (h *liveHarness) turn(pcm []byte) {
	h.t.Helper()
	for attempt := 0; attempt < 2; attempt++ {
		h.sendPCM(pcm)
		if err := h.waitIdle(150 * time.Second); err == nil {
			h.t.Logf("live heard: %q", h.finalText())
			h.settled()
			return
		} else {
			h.t.Logf("live turn attempt %d failed: %v", attempt+1, err)
			time.Sleep(500 * time.Millisecond)
		}
	}
	h.t.Fatalf("live turn failed twice")
}

func (h *liveHarness) waitIdle(timeout time.Duration) error {
	deadline := time.After(timeout)
	for {
		select {
		case msg, ok := <-h.msgs:
			if !ok {
				return fmt.Errorf("socket closed")
			}
			switch msg["type"] {
			case "error":
				return fmt.Errorf("gateway error: %v", msg)
			case "idle":
				return nil
			}
		case <-deadline:
			return fmt.Errorf("timeout waiting for idle")
		}
	}
}

// resetDraft clears an abandoned draft and gate between invoice attempts.
func (f *fixture) resetDraft(t *testing.T, sessionID string) {
	t.Helper()
	ctx := context.Background()
	turn, _, err := f.mgr.Begin(ctx, sessionID)
	if err != nil {
		t.Fatalf("reset draft begin: %v", err)
	}
	turn.SetIdentity(f.bizID.Hex(), f.userID.Hex())
	if err := f.mgr.Apply(turn, func(s *voice.State) error {
		s.Draft = voice.Draft{}
		s.Pending = nil
		return nil
	}); err != nil {
		t.Fatalf("reset draft apply: %v", err)
	}
	if err := f.mgr.Settle(turn); err != nil {
		t.Fatalf("reset draft settle: %v", err)
	}
}

// seedBillDraft installs one verified line so the barge-in test starts from a
// known Base without depending on the live model.
func (f *fixture) seedBillDraft(t *testing.T, sessionID string) {
	t.Helper()
	ctx := context.Background()
	turn, _, err := f.mgr.Begin(ctx, sessionID)
	if err != nil {
		t.Fatalf("seed draft begin: %v", err)
	}
	turn.SetIdentity(f.bizID.Hex(), f.userID.Hex())
	if err := f.mgr.Apply(turn, func(s *voice.State) error {
		s.Pending = nil
		s.Draft = voice.Draft{
			Kind:         "bill",
			CustomerID:   f.custID.Hex(),
			CustomerName: "Shaam",
			Lines: []voice.DraftLine{{
				ItemID: f.itemID.Hex(), ItemName: "biscuits",
				Qty: "1", Unit: "packet", AmountMode: "rate", RatePaise: 3000,
			}},
			Said: "1 packet biscuits 30 rupaye packet",
		}
		return nil
	}); err != nil {
		t.Fatalf("seed draft apply: %v", err)
	}
	if err := f.mgr.Settle(turn); err != nil {
		t.Fatalf("seed draft settle: %v", err)
	}
}

func (h *liveHarness) logState(label string) {
	st := h.settled()
	h.t.Logf("live state %s: kind=%q lines=%d pending=%v", label, st.Draft.Kind, len(st.Draft.Lines), st.Pending != nil)
}

func (h *liveHarness) finalText() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.lastFinal
}

func (h *liveHarness) settled() voice.State {
	h.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		st, err := h.f.mgr.Resume(context.Background(), "ses-live-smoke")
		if err != nil {
			h.t.Fatalf("live resume: %v", err)
		}
		if st.Base == nil {
			return st
		}
		time.Sleep(10 * time.Millisecond)
	}
	h.t.Fatalf("live turn did not settle")
	return voice.State{}
}

func (h *liveHarness) readUntil(want string, timeout time.Duration) map[string]any {
	h.t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case msg, ok := <-h.msgs:
			if !ok {
				h.t.Fatalf("live socket closed waiting for %q", want)
			}
			if msg["type"] == "error" {
				h.t.Fatalf("live gateway error while waiting for %q: %v", want, msg)
			}
			if msg["type"] == want {
				return msg
			}
		case <-deadline:
			h.t.Fatalf("live timeout waiting for %q", want)
		}
	}
}

func (h *liveHarness) read(deadline time.Time) map[string]any {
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

// synthesize renders the owner's command with real Sarvam TTS at 16 kHz PCM16.
func synthesize(t *testing.T, client *tts.Client, text string) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	sess, err := client.Dial(ctx, tts.Options{
		Language:      "hi-IN",
		Speaker:       tts.SpeakerForLanguage("hinglish"),
		SampleRate:    16000,
		Codec:         "linear16",
		Preprocessing: true,
	})
	if err != nil {
		t.Fatalf("live synth dial: %v", err)
	}
	defer sess.Close()

	var (
		mu  sync.Mutex
		pcm []byte
	)
	sess.OnAudio(func(c tts.Chunk) {
		mu.Lock()
		pcm = append(pcm, c.Data...)
		mu.Unlock()
	})
	if err := sess.SendText(text); err != nil {
		t.Fatalf("live synth send: %v", err)
	}
	if err := sess.Flush(); err != nil {
		t.Fatalf("live synth flush: %v", err)
	}
	if err := sess.WaitFinal(ctx, 60*time.Second); err != nil {
		t.Fatalf("live synth final: %v", err)
	}
	mu.Lock()
	out := append([]byte(nil), pcm...)
	mu.Unlock()
	if len(out) < 3200 {
		t.Fatalf("live synth %q produced %d bytes", text, len(out))
	}
	return out
}

type loggingChat struct {
	inner brain.Chat
	t     *testing.T
}

func (c loggingChat) Complete(ctx context.Context, req brain.ChatRequest) (brain.ChatResponse, error) {
	resp, err := c.inner.Complete(ctx, req)
	names := make([]string, 0, len(resp.ToolCalls))
	for _, call := range resp.ToolCalls {
		names = append(names, call.Name)
	}
	c.t.Logf("live groq: tools=%v content_len=%d err=%v", names, len(resp.Content), err)
	return resp, err
}

func testLogger(t *testing.T) *slog.Logger {
	return slog.New(slog.NewTextHandler(testWriter{t}, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimSpace(string(p)))
	return len(p), nil
}
