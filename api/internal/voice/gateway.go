package voice

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"vocalflow/api/internal/memory"
	"vocalflow/api/internal/stt"
	"vocalflow/api/internal/telemetry"
	"vocalflow/api/internal/tts"
)

// The full-duplex gateway. It is deliberately thin: it moves audio, enforces the
// turn boundary, and delegates every decision to the layers below it.
//
//	client PCM ──► echo gate ──► Sarvam realtime STT ──► finals
//	                                                      │
//	                                          final-gap collector
//	                                                      │
//	                                            Responder (Phase 2: Groq)
//	                                                      │
//	client PCM ◄── audio frames ◄── Sarvam bulbul TTS ◄── sentences
//
// Barge-in: a VAD speech_start while a turn is speaking flushes the client
// player, cancels the turn context (which rolls the draft back to its Base) and
// promotes a pre-dialled TTS socket so the next reply pays no reconnect.

const (
	// DefaultFinalGap is how long to wait after the last final before treating
	// the turn as complete. Sarvam closes a segment at every pause longer than
	// silence_duration_ms, so a delay is what joins "Ramesh ka bill" and
	// "bees packet biscuits" into one answer.
	DefaultFinalGap = 900 * time.Millisecond

	// DefaultDictationGap joins segments of a spoken form answer. Dictation has
	// no turn to dispatch, so without this gap a name or UPI ID split by a pause
	// would be delivered as two "final" transcripts and the client would act on
	// the first one.
	DefaultDictationGap = 600 * time.Millisecond

	// audioSampleRate is both what we ask Sarvam for and what the client plays.
	audioSampleRate = 16000
)

// Responder produces the spoken reply for a finalized transcript. Phase 1 ships
// a template responder; Phase 2 replaces it with the Groq tool-calling brain
// without touching the gateway.
type Responder interface {
	Reply(ctx context.Context, turn *Turn, transcript string, st State) (string, error)
}

// SessionInfo is what the authenticated HTTP layer already knows.
type SessionInfo struct {
	SessionID  string
	BusinessID string
	UserID     string
	Language   string
	Keyterms   []string
	// Dictation sessions stream transcripts only: no brain turn, no TTS. The
	// onboarding flow uses this so a filled form cannot trigger a chat reply.
	Dictation bool
	// RequireSpeakerVerification turns spoken turns into verified turns: the
	// utterance audio must match the enrolled voiceprint before Reply runs.
	RequireSpeakerVerification bool
}

// Gateway owns the shared clients; one per process.
// SummarySink stores one deterministic session summary.
type SummarySink interface {
	SaveSummary(ctx context.Context, businessID, text string, endedAt time.Time) error
}

type Gateway struct {
	Manager *Manager
	STT     stt.LiveTranscriber
	TTS     *tts.Client
	Reply   Responder
	Log     *slog.Logger

	FinalGap     time.Duration
	DictationGap time.Duration
	BargeInTail  time.Duration

	// SessionSummaries persists the Go-generated summary when a session closes.
	// Nil disables the feature; the session still works.
	SessionSummaries SummarySink

	// Verifier gates spoken turns when a session requires speaker
	// verification. Nil means the feature is not configured and a locked
	// session fails closed.
	Verifier SpeakerVerifier
	// TrustWindow is how long a short utterance may ride on a recent success.
	// Zero uses DefaultTrustWindow.
	TrustWindow time.Duration

	// EchoGate drops inbound microphone frames while playback is queued. Keep it
	// on when the browser's echo cancellation is weak; turn it off when AEC is
	// good, so server-side VAD can hear a barge-in during playback.
	//
	// Either way an explicit `{"type":"barge_in"}` control frame always
	// interrupts, because JSON is never gated.
	EchoGate *bool

	// Metrics is exported by GET /v1/voice/stats. It is created lazily so tests
	// and embedders do not have to construct it.
	Metrics     *Metrics
	metricsOnce sync.Once
}

// metrics returns the process metrics, creating them on first use.
func (g *Gateway) metrics() *Metrics {
	if g == nil {
		return nil
	}
	g.metricsOnce.Do(func() {
		if g.Metrics == nil {
			g.Metrics = NewMetrics()
		}
	})
	return g.Metrics
}

// Stats snapshots the voice counters. A nil gateway is a zero snapshot so the
// HTTP handler can answer before the gateway is configured.
func (g *Gateway) Stats() map[string]int64 {
	if g == nil {
		return (*Metrics)(nil).Snapshot()
	}
	return g.metrics().Snapshot()
}

func (g *Gateway) echoGateEnabled() bool {
	if g.EchoGate == nil {
		return true
	}
	return *g.EchoGate
}

func (g *Gateway) gap() time.Duration {
	if g.FinalGap > 0 {
		return g.FinalGap
	}
	return DefaultFinalGap
}

func (g *Gateway) dictationGap() time.Duration {
	if g.DictationGap > 0 {
		return g.DictationGap
	}
	return DefaultDictationGap
}

func (g *Gateway) tail() time.Duration {
	if g.BargeInTail > 0 {
		return g.BargeInTail
	}
	return DefaultTail
}

func (g *Gateway) log() *slog.Logger {
	if g.Log != nil {
		return g.Log
	}
	return slog.Default()
}

type clientMessage struct {
	Type      string `json:"type"`
	Text      string `json:"text,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	Language  string `json:"language,omitempty"`
	Mode      string `json:"mode,omitempty"`
}

type gwSession struct {
	g   *Gateway
	ws  *websocket.Conn
	ctx context.Context

	info    SessionInfo
	spk     *Speaker
	gateMic bool
	live    stt.LiveSession
	pool    *ttsPool

	writeMu sync.Mutex

	mu      sync.Mutex
	current *Turn
	pending []string
	// pendingLang is the language the recogniser heard for the buffered
	// finals; it rides with them into the next dispatch. Guarded by mu.
	pendingLang  string
	finalTimer   *time.Timer
	turnSeq      int64
	dictationSeq int64
	sentence     int
	speaking     bool
	closed       bool
	dictation    bool

	// Speaker-verification buffer. Guarded by audioMu, separately from mu,
	// because readLoop (producer) and runTurn (consumer) touch it from
	// different goroutines and dispatch is its only consumer.
	audioMu       sync.Mutex
	audioBuf      []byte
	pendingCheck  *speakerPending
	verifiedUntil time.Time

	// Per-turn telemetry. All fields are guarded by mu.
	turnStarted       time.Time
	speechStartAt     time.Time
	sttFirstPartialAt time.Time
	sttFinalAt        time.Time
	firstAudioAt      time.Time
	firstAudio        bool
	bargedSeq         int64
}

// Serve runs one authenticated voice session until the socket closes.
func (g *Gateway) Serve(ctx context.Context, ws *websocket.Conn, info SessionInfo) error {
	if g.Manager == nil || g.STT == nil || g.TTS == nil || g.Reply == nil {
		return fmt.Errorf("voice: gateway is not fully configured")
	}
	if info.SessionID == "" {
		info.SessionID = randomSessionID()
	}

	metrics := g.metrics()
	metrics.AddActive(1)
	defer metrics.AddActive(-1)

	// A socket that resumes an existing session is an STT re-dial after a
	// reconnect, which is what the counter is for.
	if st, err := g.Manager.Resume(ctx, info.SessionID); err == nil && st.Seq > 0 {
		metrics.STTReconnect()
	}

	s := &gwSession{
		g:         g,
		ws:        ws,
		ctx:       ctx,
		info:      info,
		spk:       NewSpeaker(g.tail()),
		gateMic:   g.echoGateEnabled(),
		dictation: info.Dictation,
	}
	defer s.close()

	if err := s.sendJSON(map[string]any{
		"type":            "ready",
		"session_id":      info.SessionID,
		"tts_sample_rate": audioSampleRate,
	}); err != nil {
		return err
	}

	live, err := g.STT.DialLive(ctx, stt.Request{
		Language: info.Language,
		Keyterms: info.Keyterms,
	})
	if err != nil {
		s.sendError("STT_UNAVAILABLE", "Speech recognition is unavailable.", err)
		return err
	}
	if err := s.attachLive(live); err != nil {
		live.Close()
		s.sendError("STT_UNSUPPORTED", "This recogniser cannot stream transcripts.", err)
		return err
	}
	if er, ok := live.(stt.ErrorReporter); ok {
		go s.watchSTT(er)
	}

	// Dictation has no spoken replies; do not pay for two TTS handshakes on the
	// onboarding path. Conversation sessions keep the warm active+spare pool.
	if !info.Dictation {
		pool, err := newTTSPool(ctx, g.TTS, ttsOptions(info.Language), s.onAudio, g.log())
		if err != nil {
			metrics.TTSError()
			s.sendError("TTS_UNAVAILABLE", "Speech output is unavailable.", err)
			return err
		}
		s.pool = pool
	}

	return s.readLoop()
}

// attachLive wires a live STT session into this gateway session. It is used on
// the first dial and after a redial, so the callbacks are registered once.
func (s *gwSession) attachLive(live stt.LiveSession) error {
	finalist, ok := live.(stt.FinalListener)
	if !ok {
		return fmt.Errorf("voice: stt session does not deliver finals incrementally")
	}
	finalist.OnFinal(s.onFinal)

	live.OnInterim(func(text string) {
		if strings.TrimSpace(text) == "" {
			return
		}
		s.mu.Lock()
		if s.sttFirstPartialAt.IsZero() {
			s.sttFirstPartialAt = time.Now()
		}
		s.mu.Unlock()
		// The next turn begins after the final-gap collector. Tagging the partial
		// with current+1 keeps it ahead of the previous turn instead of looking
		// like a stale frame from turn 0.
		_ = s.sendJSON(map[string]any{"type": "partial", "text": text, "turn_seq": s.currentSeq() + 1})
	})
	if sig, ok := live.(stt.SpeechSignal); ok {
		sig.OnSpeech(func(start bool) {
			if start {
				s.onSpeechStart()
			}
		})
	}

	s.mu.Lock()
	s.live = live
	s.mu.Unlock()
	return nil
}

func (s *gwSession) currentLive() stt.LiveSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.live
}

// watchSTT redials when the live recogniser dies. It deliberately follows the
// new session's error channel after a successful redial.
const maxSTTRedials = 3

func (s *gwSession) watchSTT(er stt.ErrorReporter) {
	attempts := 0
	for {
		select {
		case <-s.ctx.Done():
			return
		case err, ok := <-er.Errors():
			if !ok {
				return
			}
			s.sendError("STT_DISCONNECTED", "Speech recognition dropped. Retrying…", err)
			if attempts >= maxSTTRedials {
				s.sendError("STT_UNAVAILABLE", "Speech recognition is unavailable.", err)
				return
			}
			attempts++
			delay := time.Duration(250*attempts) * time.Millisecond
			select {
			case <-time.After(delay):
			case <-s.ctx.Done():
				return
			}
			if s.ctx.Err() != nil {
				return
			}
			live := s.redialSTT()
			if live == nil {
				return
			}
			next, ok := live.(stt.ErrorReporter)
			if !ok {
				return
			}
			er = next
		}
	}
}

func (s *gwSession) redialSTT() stt.LiveSession {
	if old := s.currentLive(); old != nil {
		old.Close()
	}
	live, err := s.g.STT.DialLive(s.ctx, stt.Request{
		Language: s.info.Language,
		Keyterms: s.info.Keyterms,
	})
	if err != nil {
		s.mu.Lock()
		s.live = nil
		s.mu.Unlock()
		s.sendError("STT_UNAVAILABLE", "Speech recognition is unavailable.", err)
		return nil
	}
	if err := s.attachLive(live); err != nil {
		live.Close()
		s.mu.Lock()
		s.live = nil
		s.mu.Unlock()
		s.sendError("STT_UNSUPPORTED", "This recogniser cannot stream transcripts.", err)
		return nil
	}
	// The client paused its VAD while waiting for the turn that just died.
	// Announce that the recogniser is back so the mic reopens and the owner's
	// next word is captured instead of feeding another inactivity timeout.
	_ = s.sendJSON(map[string]any{"type": "listening"})
	return live
}

func (s *gwSession) readLoop() error {
	for {
		typ, data, err := s.ws.Read(s.ctx)
		if err != nil {
			return nil
		}

		switch typ {
		case websocket.MessageBinary:
			// Echo gate: never feed the bot's own voice back into the recogniser.
			if s.gateMic && s.spk.DropMic() {
				continue
			}
			s.appendSpeakerAudio(data)
			if live := s.currentLive(); live != nil {
				if err := live.WritePCM(pcm16(data)); err != nil {
					s.g.log().Warn("voice: stt write failed", "err", err)
				}
			}

		case websocket.MessageText:
			var msg clientMessage
			if err := json.Unmarshal(data, &msg); err != nil {
				s.sendError("BAD_REQUEST", "Malformed message.", err)
				continue
			}
			switch msg.Type {
			case "ping":
				_ = s.sendJSON(map[string]any{"type": "pong"})
			case "stop":
				_ = s.sendJSON(map[string]any{"type": "stopped"})
				return nil
			case "barge_in":
				// Client-side VAD heard the owner while audio was playing. This is
				// the only interrupt signal available when the echo gate is on.
				s.bargeIn()
			case "utterance_end":
				// Start verifying now so it overlaps the final-gap wait. The
				// buffer itself is only consumed at dispatch.
				s.startEarlySpeakerCheck()
			case "finalize":
				s.submitControl("finalize bill")
			case "cancel":
				s.submitControl("cancel bill")
			case "text":
				// Typed escape hatch: the same pipeline, no audio.
				if text := strings.TrimSpace(msg.Text); text != "" {
					s.onFinal(stt.Result{Text: text, Language: s.info.Language})
				}
			case "start":
				// The language is fixed at dial time from the socket query. A later
				// start frame must not silently change it without a redial.
				if msg.Mode == "dictation" {
					s.mu.Lock()
					s.dictation = true
					s.mu.Unlock()
				}
			}
		}
	}
}

// submitControl turns a screen control into the same turn a spoken phrase would
// produce. It keeps the buttons working without a second brain path.
func (s *gwSession) submitControl(text string) {
	s.onFinal(stt.Result{Text: text, Language: s.info.Language})
}

// onFinal buffers finalized segments and dispatches once the speaker has
// actually stopped talking.
func (s *gwSession) onFinal(res stt.Result) {
	text := strings.TrimSpace(res.Text)
	if text == "" {
		return
	}

	s.mu.Lock()
	// Conversation finals belong to the turn that dispatch will create next.
	// Dictation has no turn at all, so it uses its own monotonic sequence.
	seq := s.turnSeq + 1
	if s.dictation {
		s.dictationSeq++
		seq = s.dictationSeq
	}
	s.pending = append(s.pending, text)
	// Keep the language the recogniser detected for this segment; the latest
	// segment wins when one turn spans several.
	if res.Language != "" {
		s.pendingLang = res.Language
	}
	s.sttFinalAt = time.Now()
	if s.finalTimer != nil {
		s.finalTimer.Stop()
	}
	gap := s.g.gap()
	typ := "final"
	if s.dictation {
		// Dictation acts on one joined answer, not one segment. Send the segment
		// as an interim caption and let dispatch emit the single final after the
		// speaker has stopped.
		gap = s.g.dictationGap()
		typ = "partial"
	}
	s.finalTimer = time.AfterFunc(gap, s.dispatch)
	s.mu.Unlock()

	_ = s.sendJSON(map[string]any{"type": typ, "text": text, "turn_seq": seq})
}

func (s *gwSession) dispatch() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	text := strings.Join(s.pending, " ")
	dictation := s.dictation
	seq := s.dictationSeq
	pendingLang := s.pendingLang
	s.pending = nil
	s.pendingLang = ""
	s.finalTimer = nil
	s.mu.Unlock()

	if strings.TrimSpace(text) == "" {
		return
	}

	// What the recogniser actually heard and which language it tagged, at INFO:
	// an echo-style complaint cannot be diagnosed from outcome counters alone.
	s.g.log().Info("voice.final", "text", text, "lang", pendingLang)

	// Dispatch is the only consumer of the speaker buffer: everything since
	// the previous dispatch belongs to this turn, and nothing a client sends
	// in between (start, text, barge_in) can clear it.
	audio, pendingCheck := s.takeSpeakerAudio()

	// Dictation feeds a form: emit the joined transcript once and do not create
	// a chat turn. A turn would make the general assistant answer onboarding
	// questions out loud, which is exactly what the silent flow forbids.
	if dictation {
		_ = s.sendJSON(map[string]any{"type": "final", "text": text, "turn_seq": seq})
		return
	}

	// Latest speech wins: if the previous answer is still being spoken, the new
	// utterance interrupts it rather than queueing behind it.
	if s.isSpeaking() {
		s.bargeIn()
	}
	go s.runTurn(text, pendingLang, audio, pendingCheck)
}

func (s *gwSession) runTurn(text, detectedLang string, audio []byte, pendingCheck *speakerPending) {
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	start := time.Now()

	turn, st, err := s.g.Manager.Begin(ctx, s.info.SessionID)
	if err != nil {
		s.sendError("TURN_FAILED", "Could not start the turn.", err)
		return
	}
	turn.SetIdentity(s.info.BusinessID, s.info.UserID)
	turn.SetVocabHook(func(name string) { s.learnName(name) })
	// The recogniser's per-utterance detection travels with the turn, so the
	// brain can answer in the language the owner actually spoke.
	turn.SetDetectedLanguage(detectedLang)

	s.mu.Lock()
	s.current = turn
	s.turnSeq = turn.Seq()
	s.sentence = 0
	s.turnStarted = start
	s.firstAudio = false
	s.firstAudioAt = time.Time{}
	s.bargedSeq = 0
	finalAt := s.sttFinalAt
	s.mu.Unlock()

	metrics := s.g.metrics()
	brainMS := time.Duration(0)
	outcome := telemetry.Read

	// Everything after Begin runs on the turn's own context. Cancelling the turn
	// (barge-in) must cancel the reply and the synthesis with it; a context
	// created here would stay alive and surface a socket error instead.
	turnCtx := turn.Context()
	telCtx, _ := telemetry.NewTurn(turnCtx)
	defer func() {
		s.logTurn(turn.Seq(), start, finalAt, brainMS, telCtx, outcome)
	}()

	defer func() {
		s.mu.Lock()
		if s.current == turn {
			s.current = nil
			s.speaking = false
		}
		s.mu.Unlock()
	}()

	// Voice lock: a spoken turn is verified before the brain sees it. A
	// blocked turn is rolled back here, so no tool, draft or write can run.
	if block := s.enforceSpeaker(audio, pendingCheck, st.Pending != nil); block != nil {
		outcome = telemetry.Error
		s.sendSpeakerBlock(turnCtx, block)
		_ = s.g.Manager.Rollback(turn)
		return
	}

	brainStart := time.Now()
	reply, err := s.g.Reply.Reply(telCtx, turn, text, st)
	brainMS = time.Since(brainStart)
	if err == nil {
		// The exact spoken text, so a wrong reply is attributable to a path
		// (gate prompt, model free text, Go-rendered ack) in the logs.
		s.g.log().Info("voice.reply", "turn", turn.Seq(), "reply", reply)
	}
	if err != nil {
		if errors.Is(err, context.Canceled) {
			outcome = telemetry.BargeIn
		} else {
			outcome = telemetry.Error
			s.sendError("TURN_FAILED", "Could not work that out.", err)
		}
		_ = s.g.Manager.Rollback(turn)
		return
	}
	if _, _, o := telemetry.Snapshot(telCtx); o != "" {
		outcome = o
	}

	// The owner reads along while the assistant speaks: ship the exact spoken
	// text as a card before the audio starts.
	_ = s.sendJSON(map[string]any{"type": "reply", "turn_seq": turn.Seq(), "text": reply})

	if err := s.speak(turnCtx, reply); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			outcome = telemetry.BargeIn
			_ = s.g.Manager.Rollback(turn)
			return
		}
		outcome = telemetry.Error
		metrics.TTSError()
		s.sendError("TTS_FAILED", "Could not speak the answer.", err)
		_ = s.g.Manager.Rollback(turn)
		return
	}

	if err := s.g.Manager.Settle(turn); err != nil {
		s.g.log().Warn("voice: settle failed", "err", err, "turn", turn.Seq())
	} else {
		metrics.TurnCompleted()
	}
}

// logTurn emits the zero-PII turn summary. It is called once per settled,
// interrupted or failed turn and never includes transcript text or names.
func (s *gwSession) logTurn(seq int64, start, finalAt time.Time, brainMS time.Duration, ctx context.Context, outcome telemetry.Outcome) {
	promptBytes, prefixHash, recorded := telemetry.Snapshot(ctx)
	switch {
	case recorded == telemetry.Committed:
		// A write landed before the turn ended; that is the strongest truth.
		outcome = recorded
	case outcome == telemetry.BargeIn || outcome == telemetry.Error:
		// The gateway's transport outcome wins over a tentative clarification.
	case recorded != "":
		outcome = recorded
	}
	if outcome == "" {
		outcome = telemetry.Read
	}

	sttToBrainMS := int64(-1)
	if !finalAt.IsZero() {
		sttToBrainMS = start.Sub(finalAt).Milliseconds()
	}

	s.mu.Lock()
	firstAudioMS := int64(-1)
	if s.firstAudio {
		firstAudioMS = s.firstAudioAt.Sub(start).Milliseconds()
	}
	speechStart := s.speechStartAt
	firstPartial := s.sttFirstPartialAt
	firstAudioAt := s.firstAudioAt
	firstAudio := s.firstAudio
	s.mu.Unlock()

	firstPartialMS, sttFinalMS, firstAudioFromSpeechMS, totalMS := int64(-1), int64(-1), int64(-1), int64(-1)
	if !speechStart.IsZero() {
		if !firstPartial.IsZero() {
			firstPartialMS = firstPartial.Sub(speechStart).Milliseconds()
		}
		if !finalAt.IsZero() {
			sttFinalMS = finalAt.Sub(speechStart).Milliseconds()
		}
		if firstAudio {
			firstAudioFromSpeechMS = firstAudioAt.Sub(speechStart).Milliseconds()
		}
		totalMS = time.Since(speechStart).Milliseconds()
	}

	decisionRoute, decisionMS, toolsSent := telemetry.RouteSnapshot(ctx)
	s.g.log().Info("voice.turn",
		"turn_seq", seq,
		"turn_outcome", string(outcome),
		"decision_route", decisionRoute,
		"decision_ms", decisionMS,
		"tools_sent_count", toolsSent,
		"stt_to_brain_ms", sttToBrainMS,
		"brain_ms", brainMS.Milliseconds(),
		"first_audio_ms", firstAudioMS,
		"total_turn_ms", time.Since(start).Milliseconds(),
		"prompt_bytes", promptBytes,
		"prefix_hash", prefixHash,
	)

	_ = s.sendJSON(map[string]any{
		"type":                 "turn_metrics",
		"turn_seq":             seq,
		"stt_first_partial_ms": firstPartialMS,
		"stt_final_ms":         sttFinalMS,
		"brain_reply_ms":       brainMS.Milliseconds(),
		"tts_first_audio_ms":   firstAudioFromSpeechMS,
		"total_ms":             totalMS,
	})
}

// speak streams one reply, sentence by sentence, reusing the active TTS socket.
func (s *gwSession) speak(ctx context.Context, reply string) error {
	sentences := splitSentences(reply, 140)
	if len(sentences) == 0 {
		// A tool-only turn can produce no spoken sentence. The client still needs
		// the terminal state, or it waits forever for idle and never reopens VAD.
		s.mu.Lock()
		s.speaking = false
		seq := s.turnSeq
		s.mu.Unlock()
		_ = s.sendJSON(map[string]any{"type": "idle", "turn_seq": seq})
		return nil
	}

	for i, sentence := range sentences {
		if err := ctx.Err(); err != nil {
			return err
		}

		s.mu.Lock()
		s.sentence = i
		s.speaking = true
		seq := s.turnSeq
		s.mu.Unlock()

		if i == 0 {
			_ = s.sendJSON(map[string]any{"type": "speaking", "turn_seq": seq})
		}

		sess, err := s.pool.Active()
		if err != nil {
			return s.ttsFailure(ctx, err)
		}
		if err := sess.SendText(sentence); err != nil {
			return s.ttsFailure(ctx, err)
		}
		if err := sess.Flush(); err != nil {
			return s.ttsFailure(ctx, err)
		}
		if err := sess.WaitFinal(ctx, 30*time.Second); err != nil {
			// A barge-in closes the socket under us; that is a cancellation, not
			// a failure, and must never surface as an error card.
			return s.ttsFailure(ctx, err)
		}
	}

	s.mu.Lock()
	s.speaking = false
	s.mu.Unlock()
	_ = s.sendJSON(map[string]any{"type": "idle", "turn_seq": s.currentSeq()})
	return nil
}

// onAudio ships one TTS chunk to the client, tagged so a stale frame can never
// be played over a newer turn.
func (s *gwSession) onAudio(chunk tts.Chunk) {
	if len(chunk.Data) == 0 {
		return
	}

	s.mu.Lock()
	if !s.firstAudio {
		s.firstAudio = true
		s.firstAudioAt = time.Now()
	}
	seq := s.turnSeq
	sentence := s.sentence
	s.mu.Unlock()

	// One synthesis chunk can be several seconds long (~100 KB base64). Ship it
	// in small frames so a client with a modest read limit — including a browser
	// under memory pressure — never drops the socket over frame size.
	const maxFrame = 8 << 10
	for off := 0; off < len(chunk.Data); off += maxFrame {
		end := off + maxFrame
		if end > len(chunk.Data) {
			end = len(chunk.Data)
		}
		part := chunk.Data[off:end]

		playFor := time.Duration(len(part)/2) * time.Second / audioSampleRate
		s.spk.Queue(time.Now().Add(playFor))

		_ = s.sendJSON(map[string]any{
			"type":           "audio",
			"turn_seq":       seq,
			"sentence_index": sentence,
			"sample_rate":    audioSampleRate,
			"audio":          base64.StdEncoding.EncodeToString(part),
		})
	}
}

// onSpeechStart is the barge-in trigger.
func (s *gwSession) onSpeechStart() {
	s.mu.Lock()
	s.speechStartAt = time.Now()
	s.sttFirstPartialAt = time.Time{}
	s.mu.Unlock()
	if !s.isSpeaking() {
		return // a fresh utterance, not an interruption
	}
	s.bargeIn()
}

func (s *gwSession) bargeIn() {
	s.mu.Lock()
	turn := s.current
	seq := s.turnSeq
	count := turn != nil && s.bargedSeq != seq
	if count {
		s.bargedSeq = seq
	}
	s.speaking = false
	s.mu.Unlock()

	if count {
		s.g.metrics().TurnBargeIn()
	}

	// 1. The client stops playing immediately, and the microphone reopens now
	// rather than after the ring-out tail: the owner is speaking.
	_ = s.sendJSON(map[string]any{"type": "flush_audio", "turn_seq": seq})
	// Keep the echo gate closed for one tail after the flush: the first burst
	// after a barge-in is often the assistant's own voice that the client's
	// VAD collected during playback. A real interruption keeps talking and is
	// captured fresh once the gate reopens.
	s.spk.FlushWithTail(s.g.tail())

	// 2. The turn is abandoned; its draft rolls back to the base it started from.
	if turn != nil {
		turn.Cancel()
		if err := s.g.Manager.Rollback(turn); err != nil && !errors.Is(err, ErrStaleTurn) {
			s.g.log().Warn("voice: barge-in rollback", "err", err)
		}
	}

	// 3. The interrupted socket is replaced by the pre-dialled spare.
	if s.pool != nil {
		s.pool.Interrupt()
	}

	_ = s.sendJSON(map[string]any{"type": "interrupted", "turn_seq": seq})
}

// learnName nudges the recogniser toward a name the shop just added. Keyterms are
// connection-scoped and cannot be updated mid-stream, so the free-text prompt hint
// is the only mid-session vocabulary lever the socket exposes.
func (s *gwSession) learnName(name string) {
	live := s.currentLive()
	up, ok := live.(interface{ UpdatePrompt(string) error })
	if !ok {
		return
	}
	_ = up.UpdatePrompt("Shop vocabulary includes the customer name " + name + ".")
}

func (s *gwSession) isSpeaking() bool {
	s.mu.Lock()
	speaking := s.speaking
	s.mu.Unlock()
	return speaking || s.spk.Speaking()
}

func (s *gwSession) currentSeq() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.turnSeq
}

func (s *gwSession) sendJSON(v any) error {
	if s.ctx == nil || s.ws == nil {
		return nil
	}
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), 5*time.Second)
	defer cancel()
	return s.ws.Write(ctx, websocket.MessageText, payload)
}

func (s *gwSession) sendError(code, message string, cause error) {
	if cause != nil {
		s.g.log().Warn("voice: gateway error", "code", code, "err", cause)
	}
	retryable := code == "STT_DISCONNECTED" || code == "STT_UNAVAILABLE" ||
		code == "TTS_FAILED" || code == "TURN_FAILED"
	_ = s.sendJSON(map[string]any{
		"type":       "error",
		"code":       code,
		"message":    message,
		"message_en": message,
		"message_hi": message,
		"retryable":  retryable,
	})
}

func (s *gwSession) close() {
	// The WebSocket context is already cancelled here, so the summary write gets
	// its own detached deadline: otherwise the Mongo write would be aborted.
	if s.g.SessionSummaries != nil && s.info.BusinessID != "" {
		detach, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if st, err := s.g.Manager.Resume(detach, s.info.SessionID); err == nil && st.Committed != nil {
			if summary := summariseSession(st.Committed); summary != "" {
				_ = s.g.SessionSummaries.SaveSummary(detach, s.info.BusinessID, summary, time.Now().UTC())
			}
		}
		cancel()
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	if s.finalTimer != nil {
		s.finalTimer.Stop()
	}
	turn := s.current
	s.mu.Unlock()

	if turn != nil {
		turn.Cancel()
		_ = s.g.Manager.Rollback(turn)
	}
	if live := s.currentLive(); live != nil {
		live.Close()
	}
	if s.pool != nil {
		s.pool.Close()
	}
}

// ttsOptions maps the conversation language onto a voice. One persona covers
// Hindi and Hinglish so the assistant never changes identity mid-sentence.
func ttsOptions(language string) tts.Options {
	opts := tts.Options{
		Language:      "hi-IN",
		Speaker:       tts.SpeakerForLanguage(language),
		SampleRate:    audioSampleRate,
		Codec:         "linear16",
		Preprocessing: true,
	}
	if stt.NormalizeLanguage(language) == stt.LanguageEnglish {
		opts.Language = "en-IN"
	}
	return opts
}

// interruptedOr reports a cancelled context when the turn was interrupted,
// even if the underlying error was a closed socket.
func interruptedOr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// ttsFailure counts a real synthesis failure, but not the cancellation caused by
// a barge-in or socket close.
func (s *gwSession) ttsFailure(ctx context.Context, err error) error {
	if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		s.g.metrics().TTSError()
	}
	return interruptedOr(ctx, err)
}

// splitSentences keeps each utterance short enough to start playing quickly.
func splitSentences(text string, max int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}

	var out []string
	var cur strings.Builder

	flush := func() {
		if s := strings.TrimSpace(cur.String()); s != "" {
			out = append(out, s)
		}
		cur.Reset()
	}

	for _, r := range text {
		cur.WriteRune(r)
		switch r {
		case '.', '!', '?', '।', '\n':
			flush()
		}
		if cur.Len() >= max {
			flush()
		}
	}
	flush()
	return out
}

// summariseSession turns committed counts into the activity the summariser wants.
// Bills and payments carry a count and a total, so the first entry holds the sum
// and the remainder are zero: the rendered "2 bills (₹1,840)" is then exact.
func summariseSession(c *Committed) string {
	act := memory.SessionActivity{StartedAt: time.Now().UTC(), Stock: c.Stock, Notes: c.Notes}
	for i := 0; i < c.Bills; i++ {
		amount := int64(0)
		if i == 0 {
			amount = c.BillsTotal
		}
		act.Bills = append(act.Bills, memory.Bill{TotalPaise: amount})
	}
	for i := 0; i < c.Payments; i++ {
		amount := int64(0)
		name := ""
		if i == 0 {
			amount, name = c.PaymentsTotal, c.LastPayer
		}
		act.Payments = append(act.Payments, memory.Payment{AmountPaise: amount, Customer: name})
	}
	return memory.Summarise(act)
}

func randomSessionID() string {
	return fmt.Sprintf("vox_%d", time.Now().UnixNano())
}
