package voice_test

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

// The audio sentinels the fake recogniser reacts to. A frame starting with
// 0xBB is "the owner finished a sentence"; 0xAA is "the owner started speaking".
const (
	sentinelFinal    = 0xBB
	sentinelBargeIn  = 0xAA
	sentinelDrop     = 0xCC
	oneHundredMillis = 3200 // bytes of 16 kHz PCM16
)

type fakeSTT struct {
	srv        *httptest.Server
	dials      atomic.Int32
	final      string
	mu         sync.Mutex
	recorded   []string
	language   string
	closeAfter atomic.Int32
}

func newFakeSTT(t *testing.T, final string) *fakeSTT {
	t.Helper()
	f := &fakeSTT{final: final}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer c.CloseNow()
		f.dials.Add(1)
		f.mu.Lock()
		f.language = r.URL.Query().Get("language_code")
		f.mu.Unlock()

		_ = writeJSON(c, map[string]any{
			"event":      "session.begin",
			"request_id": "test",
			"config":     map[string]any{"model": "saaras:v4", "language_code": "auto"},
		})
		if n := f.closeAfter.Load(); n > 0 && f.dials.Load() >= n {
			return
		}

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
				if err != nil || len(raw) == 0 {
					continue
				}
				switch raw[0] {
				case sentinelDrop:
					return
				case sentinelBargeIn:
					f.record("speech_start")
					_ = writeJSON(c, map[string]any{
						"event": "vad.speech_start", "utterance_idx": 0, "confidence": 0.98,
					})
				case sentinelFinal:
					f.record("final")
					_ = writeJSON(c, map[string]any{
						"event": "transcript.final", "utterance_idx": 0,
						"text": f.final, "language": "hi-IN", "language_confidence": 0.99,
					})
				}
			}
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeSTT) record(ev string) {
	f.mu.Lock()
	f.recorded = append(f.recorded, ev)
	f.mu.Unlock()
}

func (f *fakeSTT) events() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.recorded...)
}

func (f *fakeSTT) url() string { return wsURL(f.srv.URL) }

func (f *fakeSTT) dialedLanguage() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.language
}

type fakeTTS struct {
	srv   *httptest.Server
	dials atomic.Int32

	mu       sync.Mutex
	texts    []string
	speakers []string
	served   map[int32][]string // socket id -> sentences it synthesized
	closes   int
}

func newFakeTTS(t *testing.T, finalDelay time.Duration) *fakeTTS {
	t.Helper()
	f := &fakeTTS{served: map[int32][]string{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		id := f.dials.Add(1)
		var sentences []string

		defer func() {
			c.CloseNow()
			f.mu.Lock()
			f.closes++
			f.mu.Unlock()
		}()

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
					Text    string `json:"text"`
					Speaker string `json:"speaker"`
				} `json:"data"`
			}
			if err := json.Unmarshal(data, &msg); err != nil {
				continue
			}

			switch msg.Type {
			case "config":
				f.mu.Lock()
				f.speakers = append(f.speakers, msg.Data.Speaker)
				f.mu.Unlock()
			case "text":
				sentences = append(sentences, msg.Data.Text)
				f.mu.Lock()
				f.texts = append(f.texts, msg.Data.Text)
				f.served[id] = append(f.served[id], msg.Data.Text)
				f.mu.Unlock()
			case "flush":
				// Two 100 ms chunks, then the completion event. The delay models a
				// real synthesis and keeps the turn "speaking" for the barge-in test.
				for i := 0; i < 2; i++ {
					_ = writeJSON(c, map[string]any{
						"type": "audio",
						"data": map[string]any{
							"audio":        base64.StdEncoding.EncodeToString(make([]byte, oneHundredMillis)),
							"content_type": "audio/pcm",
						},
					})
				}
				time.Sleep(finalDelay)
				_ = writeJSON(c, map[string]any{
					"type": "event",
					"data": map[string]any{"event_type": "final"},
				})
			case "ping":
				// The real server stays silent.
			}
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeTTS) url() string { return wsURL(f.srv.URL) }

func (f *fakeTTS) sentencesFor(id int32) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.served[id]...)
}

func (f *fakeTTS) closed() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closes
}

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

// harness wires a gateway against the fakes and opens one client socket.
type harness struct {
	t      *testing.T
	gw     *voice.Gateway
	client *websocket.Conn
	tts    *fakeTTS
	stt    *fakeSTT
	msgs   chan map[string]any
}

func newHarness(t *testing.T, finalDelay time.Duration) *harness {
	t.Helper()
	return newHarnessWith(t, finalDelay, true)
}

func newHarnessWith(t *testing.T, finalDelay time.Duration, echoGate bool) *harness {
	t.Helper()
	return newHarnessInfo(t, finalDelay, echoGate, voice.SessionInfo{
		SessionID: "ses-test",
		Language:  "hinglish",
	})
}

func newHarnessInfo(t *testing.T, finalDelay time.Duration, echoGate bool, info voice.SessionInfo) *harness {
	t.Helper()

	fstt := newFakeSTT(t, "bees packet biscuits")
	ftts := newFakeTTS(t, finalDelay)

	mgr := voice.NewManager(voice.NewMemStore())
	gw := &voice.Gateway{
		Manager: mgr,
		STT: stt.NewSarvamLive("test-key", "", stt.SarvamLiveConfig{
			URL:         fstt.url(),
			Endpointing: "vad",
		}),
		TTS:         tts.NewClientWithURL("test-key", "", ftts.url()),
		Reply:       voice.TemplateResponder{},
		Log:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		FinalGap:    60 * time.Millisecond,
		BargeInTail: 50 * time.Millisecond,
		EchoGate:    &echoGate,
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		_ = gw.Serve(r.Context(), c, info)
	}))
	t.Cleanup(srv.Close)

	readCtx, stopReading := context.WithCancel(context.Background())
	t.Cleanup(stopReading)

	dialCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(dialCtx, wsURL(srv.URL), nil)
	if err != nil {
		t.Fatalf("dial gateway: %v", err)
	}
	t.Cleanup(func() { c.CloseNow() })

	// One long-lived reader. A coder/websocket Read whose context is cancelled
	// closes the connection, so per-read timeouts are not an option; deadlines
	// belong on the consumer side instead.
	msgs := make(chan map[string]any, 64)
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

	return &harness{t: t, gw: gw, client: c, tts: ftts, stt: fstt, msgs: msgs}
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
			if msg["type"] == want {
				return msg
			}
		case <-deadline:
			h.t.Fatalf("did not receive %q within %s", want, timeout)
		}
	}
}

// read returns the next message, or nil once the deadline passes.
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

func (h *harness) sendAudio(sentinel byte) {
	h.t.Helper()
	buf := make([]byte, oneHundredMillis)
	buf[0] = sentinel
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := h.client.Write(ctx, websocket.MessageBinary, buf); err != nil {
		h.t.Fatalf("write audio: %v", err)
	}
}

// The Phase 1 gate: mic audio in, transcript out, speech back, barge-in
// interrupting it, and the next turn arriving on the promoted socket with no
// stale audio.
func TestGatewayFullDuplexAndBargeIn(t *testing.T) {
	h := newHarness(t, 400*time.Millisecond)

	if ready := h.readUntil("ready", 2*time.Second); ready["session_id"] != "ses-test" {
		t.Fatalf("ready session: %v", ready["session_id"])
	}

	// Turn 1: the recogniser finalizes a sentence.
	h.sendAudio(sentinelFinal)
	h.readUntil("final", 2*time.Second)

	first := h.readUntil("audio", 3*time.Second)
	if seq, _ := first["turn_seq"].(float64); seq != 1 {
		t.Fatalf("first audio turn_seq = %v, want 1", first["turn_seq"])
	}
	if h.stt.dials.Load() != 1 {
		t.Fatalf("stt dials = %d, want 1", h.stt.dials.Load())
	}
	// Active plus pre-dialled spare.
	if n := h.tts.dials.Load(); n < 2 {
		t.Fatalf("tts dials = %d, want at least 2 (active + spare)", n)
	}

	// Barge-in while the reply is still being spoken. With the echo gate on, the
	// mic frames are dropped on purpose, so the interrupt arrives as the client's
	// explicit control frame — exactly what the browser will send from its VAD.
	if err := writeJSON(h.client, map[string]any{"type": "barge_in"}); err != nil {
		t.Fatalf("write barge_in: %v", err)
	}
	flush := h.readUntil("flush_audio", 2*time.Second)
	if seq, _ := flush["turn_seq"].(float64); seq != 1 {
		t.Fatalf("flush turn_seq = %v, want 1", flush["turn_seq"])
	}

	// No stale turn-1 audio may arrive after the flush.
	deadline := time.Now().Add(350 * time.Millisecond)
	for time.Now().Before(deadline) {
		msg := h.read(deadline)
		if msg == nil {
			break
		}
		if msg["type"] == "error" {
			// An interrupted socket is a cancellation, never a failure card.
			t.Fatalf("barge-in surfaced an error: %v", msg)
		}
		if msg["type"] == "audio" {
			if seq, _ := msg["turn_seq"].(float64); seq <= 1 {
				t.Fatalf("stale audio after flush: turn_seq=%v", msg["turn_seq"])
			}
		}
	}

	// Turn 2: same pipeline, new sequence, served by the promoted socket.
	h.sendAudio(sentinelFinal)
	h.readUntil("final", 2*time.Second)
	second := h.readUntil("audio", 3*time.Second)
	if seq, _ := second["turn_seq"].(float64); seq != 2 {
		t.Fatalf("second audio turn_seq = %v, want 2", second["turn_seq"])
	}

	// The spare was refilled in the background.
	refilled := false
	for i := 0; i < 40; i++ {
		if h.tts.dials.Load() >= 3 {
			refilled = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !refilled {
		t.Fatalf("spare was not replenished after promotion: dials=%d", h.tts.dials.Load())
	}

	h.tts.mu.Lock()
	served := len(h.tts.served)
	speakers := append([]string(nil), h.tts.speakers...)
	h.tts.mu.Unlock()
	if served < 2 {
		t.Fatalf("expected at least 2 sockets to have synthesized, got %d", served)
	}
	for _, sp := range speakers {
		if sp != tts.DefaultSpeakerHI {
			t.Fatalf("hinglish turn used speaker %q, want %q", sp, tts.DefaultSpeakerHI)
		}
	}

	// The post-barge reply must come from the promoted spare (socket 2),
	// not from a newly dialled socket.
	if got := h.tts.sentencesFor(2); len(got) == 0 {
		t.Fatalf("post-barge reply did not use the warm spare (dials=%d)", h.tts.dials.Load())
	}

	// Closing the session must close every TTS socket, including the refill.
	h.client.CloseNow()
	closeDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(closeDeadline) {
		if h.tts.closed() >= int(h.tts.dials.Load()) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got, want := h.tts.closed(), int(h.tts.dials.Load()); got < want {
		t.Fatalf("leaked tts sockets after session close: closed %d of %d", got, want)
	}
}

// Typed input must run the same path without any audio, which is the escape
// hatch when the microphone or the recogniser is broken.
func TestGatewayTypedTurn(t *testing.T) {
	h := newHarness(t, 10*time.Millisecond)
	h.readUntil("ready", 2*time.Second)

	if err := writeJSON(h.client, map[string]any{"type": "text", "text": "haan kar do"}); err != nil {
		t.Fatalf("write text: %v", err)
	}

	fin := h.readUntil("final", 2*time.Second)
	if fin["text"] != "haan kar do" {
		t.Fatalf("final text = %v", fin["text"])
	}
	audio := h.readUntil("audio", 3*time.Second)
	if seq, _ := audio["turn_seq"].(float64); seq != 1 {
		t.Fatalf("typed turn_seq = %v, want 1", audio["turn_seq"])
	}
}

func TestGatewayDialsWithSessionLanguage(t *testing.T) {
	h := newHarnessInfo(t, 10*time.Millisecond, true, voice.SessionInfo{
		SessionID: "ses-hi",
		Language:  "hi",
	})
	h.readUntil("ready", 2*time.Second)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && h.stt.dialedLanguage() == "" {
		time.Sleep(5 * time.Millisecond)
	}
	if got := h.stt.dialedLanguage(); got != "hi-IN" {
		t.Fatalf("STT dial language = %q, want hi-IN", got)
	}
}

func TestGatewayRedialIsBounded(t *testing.T) {
	h := newHarness(t, 10*time.Millisecond)
	h.readUntil("ready", 2*time.Second)
	h.stt.closeAfter.Store(2)

	h.sendAudio(sentinelDrop)

	deadline := time.Now().Add(5 * time.Second)
	sawUnavailable := false
	for time.Now().Before(deadline) {
		msg := h.read(time.Now().Add(200 * time.Millisecond))
		if msg == nil {
			continue
		}
		if msg["type"] == "error" && msg["code"] == "STT_UNAVAILABLE" {
			sawUnavailable = true
			break
		}
	}
	if !sawUnavailable {
		t.Fatal("no STT_UNAVAILABLE after the redial budget")
	}
	if n := h.stt.dials.Load(); n > 4 {
		t.Fatalf("redials were not bounded: %d dials", n)
	}
}

func TestGatewayRecoversFromSTTError(t *testing.T) {
	h := newHarness(t, 10*time.Millisecond)
	h.readUntil("ready", 2*time.Second)

	h.sendAudio(sentinelDrop)

	errFrame := h.readUntil("error", 2*time.Second)
	if errFrame["code"] != "STT_DISCONNECTED" || errFrame["message_en"] == "" || errFrame["retryable"] != true {
		t.Fatalf("error frame = %+v", errFrame)
	}

	deadline := time.Now().Add(2 * time.Second)
	for h.stt.dials.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if h.stt.dials.Load() < 2 {
		t.Fatalf("STT was not redialled: dials=%d", h.stt.dials.Load())
	}
}

func TestGatewayTurnMetrics(t *testing.T) {
	h := newHarness(t, 10*time.Millisecond)
	h.readUntil("ready", 2*time.Second)

	if err := writeJSON(h.client, map[string]any{"type": "text", "text": "haan kar do"}); err != nil {
		t.Fatalf("write text: %v", err)
	}
	h.readUntil("audio", 3*time.Second)

	metrics := h.readUntil("turn_metrics", 3*time.Second)
	if seq, _ := metrics["turn_seq"].(float64); seq != 1 {
		t.Fatalf("turn_metrics turn_seq = %v, want 1", metrics["turn_seq"])
	}
	if _, ok := metrics["brain_reply_ms"]; !ok {
		t.Fatalf("turn_metrics missing brain_reply_ms: %+v", metrics)
	}
}

func TestGatewayFinalizeAndCancelFrames(t *testing.T) {
	h := newHarness(t, 10*time.Millisecond)
	h.readUntil("ready", 2*time.Second)

	if err := writeJSON(h.client, map[string]any{"type": "finalize"}); err != nil {
		t.Fatalf("write finalize: %v", err)
	}
	fin := h.readUntil("final", 2*time.Second)
	if fin["text"] != "finalize bill" {
		t.Fatalf("finalize text = %v", fin["text"])
	}

	if err := writeJSON(h.client, map[string]any{"type": "cancel"}); err != nil {
		t.Fatalf("write cancel: %v", err)
	}
	fin = h.readUntil("final", 2*time.Second)
	if fin["text"] != "cancel bill" {
		t.Fatalf("cancel text = %v", fin["text"])
	}
}

// The echo gate must never feed queued playback back to the recogniser.
func TestEchoGateMutesMicDuringPlayback(t *testing.T) {
	h := newHarness(t, 600*time.Millisecond)
	h.readUntil("ready", 2*time.Second)

	h.sendAudio(sentinelFinal)
	h.readUntil("audio", 3*time.Second) // playback is now queued

	before := h.stt.events()
	h.sendAudio(sentinelBargeIn) // would produce vad.speech_start if it reached STT
	time.Sleep(150 * time.Millisecond)

	after := h.stt.events()
	if len(after) != len(before) {
		t.Fatalf("mic frames reached the recogniser during playback: %v -> %v", before, after)
	}
}

// With the echo gate off (strong browser AEC), the server hears the owner during
// playback and Vad itself triggers the interrupt.
func TestGatewayServerVADBargeIn(t *testing.T) {
	h := newHarnessWith(t, 400*time.Millisecond, false)

	h.readUntil("ready", 2*time.Second)
	h.sendAudio(sentinelFinal)
	first := h.readUntil("audio", 3*time.Second)
	if seq, _ := first["turn_seq"].(float64); seq != 1 {
		t.Fatalf("turn_seq = %v, want 1", first["turn_seq"])
	}

	// The same frame that the echo gate would drop now reaches the recogniser,
	// which emits vad.speech_start.
	h.sendAudio(sentinelBargeIn)
	flush := h.readUntil("flush_audio", 2*time.Second)
	if seq, _ := flush["turn_seq"].(float64); seq != 1 {
		t.Fatalf("flush turn_seq = %v, want 1", flush["turn_seq"])
	}

	sawSpeech := false
	for _, ev := range h.stt.events() {
		if ev == "speech_start" {
			sawSpeech = true
		}
	}
	if !sawSpeech {
		t.Fatalf("expected a server-side speech_start, got %v", h.stt.events())
	}
}

type emptyResponder struct{}

func (emptyResponder) Reply(context.Context, *voice.Turn, string, voice.State) (string, error) {
	return "", nil
}

// A tool-only or empty model reply must still terminate the turn. Without idle,
// the client never reopens VAD and the session appears frozen.
func TestEmptyReplyStillEmitsIdle(t *testing.T) {
	h := newHarness(t, 10*time.Millisecond)
	h.gw.Reply = emptyResponder{}

	if ready := h.readUntil("ready", 2*time.Second); ready["session_id"] != "ses-test" {
		t.Fatalf("ready session: %v", ready["session_id"])
	}
	h.sendAudio(sentinelFinal)
	h.readUntil("final", 2*time.Second)
	idle := h.readUntil("idle", 2*time.Second)
	if seq, _ := idle["turn_seq"].(float64); seq != 1 {
		t.Fatalf("idle turn_seq = %v, want 1", idle["turn_seq"])
	}
}

type countingResponder struct{ calls atomic.Int32 }

func (c *countingResponder) Reply(context.Context, *voice.Turn, string, voice.State) (string, error) {
	c.calls.Add(1)
	return "the general assistant must not answer this", nil
}

// Dictation is the onboarding path: it streams transcripts only. A final must
// never start a brain turn or speak, and the session must not pre-dial TTS.
func TestDictationDoesNotRunBrainOrTTS(t *testing.T) {
	h := newHarnessInfo(t, 10*time.Millisecond, true, voice.SessionInfo{
		SessionID: "ses-dictation",
		Language:  "hinglish",
		Dictation: true,
	})
	responder := &countingResponder{}
	h.gw.Reply = responder

	if ready := h.readUntil("ready", 2*time.Second); ready["session_id"] != "ses-dictation" {
		t.Fatalf("ready session = %v", ready["session_id"])
	}
	if n := h.tts.dials.Load(); n != 0 {
		t.Fatalf("dictation pre-dialled %d tts sockets, want 0", n)
	}

	h.sendAudio(sentinelFinal)
	final := h.readUntil("final", 2*time.Second)
	if final["text"] != "bees packet biscuits" {
		t.Fatalf("final = %v", final["text"])
	}

	deadline := time.Now().Add(350 * time.Millisecond)
	for time.Now().Before(deadline) {
		msg := h.read(deadline)
		if msg == nil {
			break
		}
		switch msg["type"] {
		case "speaking", "audio", "idle":
			t.Fatalf("dictation emitted conversation frame %v", msg)
		}
	}
	if n := responder.calls.Load(); n != 0 {
		t.Fatalf("dictation called the brain %d time(s)", n)
	}
	if n := h.tts.dials.Load(); n != 0 {
		t.Fatalf("dictation dialled tts after final: %d", n)
	}
}
