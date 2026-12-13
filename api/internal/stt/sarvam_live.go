package stt

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// The realtime socket. Protocol verified against Sarvam's AsyncAPI spec:
//
//	wss://api.sarvam.ai/speech-to-text-realtime/ws
//	auth: Api-Subscription-Key header
//	config: connection query parameters
//	audio:  JSON {"event":"audio_input","audio":"<base64>"} (not binary)
//	events: session.begin, vad.speech_start, vad.speech_end,
//	        transcript.partial, transcript.final, config.updated, error
//
// Two facts that matter for the product and are not obvious from the model card:
//  1. There is no `vad_signals` flag. VAD events are emitted whenever
//     endpointing=vad, which is the default.
//  2. `keyterms` is a connection parameter only. `config.update` accepts
//     language_code, prompt, mode, stream_type, endpointing and the VAD knobs —
//     not keyterms. Refreshing vocabulary mid-session means reconnecting, or
//     updating `prompt`, which is a free-text context hint.

const (
	DefaultSarvamRealtimeURL = "wss://api.sarvam.ai/speech-to-text-realtime/ws"
	// maxLiveFrame is the server's per-frame cap in fast mode.
	maxLiveFrame = 16000
)

// SarvamLiveConfig tunes the realtime session. Zero values fall back to the
// documented defaults, with a shorter end-of-turn silence than Sarvam's 1000 ms
// because a shop owner expects the assistant to answer promptly.
type SarvamLiveConfig struct {
	URL         string
	Mode        string // transcribe | translate | verbatim | translit | codemix
	StreamType  string // fast | balanced | simulated
	Endpointing string // vad | manual
	SilenceMS   int
	Threshold   float64
	MinSpeechMS int
	PrefixPadMS int
	DialTimeout time.Duration
}

func (c SarvamLiveConfig) normalised() SarvamLiveConfig {
	if c.URL == "" {
		c.URL = DefaultSarvamRealtimeURL
	}
	if c.Mode == "" {
		c.Mode = "codemix"
	}
	if c.StreamType == "" {
		c.StreamType = "fast"
	}
	if c.Endpointing == "" {
		c.Endpointing = "vad"
	}
	if c.SilenceMS == 0 {
		c.SilenceMS = 500
	}
	if c.Threshold == 0 {
		c.Threshold = 0.3
	}
	if c.MinSpeechMS == 0 {
		c.MinSpeechMS = 250
	}
	if c.PrefixPadMS == 0 {
		c.PrefixPadMS = 300
	}
	if c.DialTimeout == 0 {
		c.DialTimeout = 10 * time.Second
	}
	return c
}

// SarvamLive is the streaming recogniser plus the batch fallback. It satisfies
// LiveTranscriber, so the turn manager can use one value for both paths.
type SarvamLive struct {
	*Sarvam
	cfg SarvamLiveConfig
}

func NewSarvamLive(apiKey, model string, cfg SarvamLiveConfig) *SarvamLive {
	return &SarvamLive{
		Sarvam: NewSarvam(apiKey, model),
		cfg:    cfg.normalised(),
	}
}

// realtimeLanguage maps the product's language names onto BCP-47. Hinglish maps
// to `auto`: Sarvam detects the language per utterance, including code-mixing.
func realtimeLanguage(language string) string {
	switch NormalizeLanguage(language) {
	case LanguageHindi:
		return "hi-IN"
	case LanguageHinglish:
		return "auto"
	default:
		return "en-IN"
	}
}

// SpeechSignal is implemented by live sessions that report VAD events.
type SpeechSignal interface {
	// OnSpeech registers a callback invoked on speech start (true) and end.
	OnSpeech(func(start bool))
}

// ManualTurn is implemented by live sessions that let the client delimit turns.
type ManualTurn interface {
	StartUtterance() error
}

type sarvamLiveSession struct {
	ws     *websocket.Conn
	ctx    context.Context
	cancel context.CancelFunc

	mu       sync.Mutex
	interim  func(string)
	onFinal  func(Result)
	onSpeech func(start bool)
	onEvent  func(raw []byte)

	finals    chan Result
	errs      chan error
	done      chan struct{}
	ready     chan struct{}
	readyOnce sync.Once
	manualEnd bool

	lastMu   sync.Mutex
	language string

	closeOnce sync.Once
}

func (l *SarvamLive) DialLive(ctx context.Context, req Request) (LiveSession, error) {
	if strings.TrimSpace(l.apiKey) == "" {
		return nil, ErrUnavailable
	}

	q := url.Values{}
	q.Set("model", l.model)
	q.Set("mode", l.cfg.Mode)
	q.Set("stream_type", l.cfg.StreamType)
	q.Set("endpointing", l.cfg.Endpointing)
	q.Set("encoding", "linear16")
	q.Set("sample_rate", "16000")
	q.Set("language_code", realtimeLanguage(req.Language))
	q.Set("threshold", strconv.FormatFloat(l.cfg.Threshold, 'f', 2, 64))
	q.Set("silence_duration_ms", strconv.Itoa(l.cfg.SilenceMS))
	q.Set("min_speech_duration_ms", strconv.Itoa(l.cfg.MinSpeechMS))
	q.Set("prefix_padding_ms", strconv.Itoa(l.cfg.PrefixPadMS))
	// keyterms is a JSON array in the query string, not a comma list:
	//   keyterms=["gehu","chawal"]
	if terms := compactKeyterms(req.Keyterms, 50); len(terms) > 0 {
		if encoded, err := json.Marshal(terms); err == nil {
			q.Set("keyterms", string(encoded))
		}
	}

	dialCtx, cancel := context.WithTimeout(ctx, l.cfg.DialTimeout)
	defer cancel()

	ws, resp, err := websocket.Dial(dialCtx, l.cfg.URL+"?"+q.Encode(), &websocket.DialOptions{
		HTTPHeader: http.Header{"Api-Subscription-Key": []string{l.apiKey}},
	})
	if err != nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			return nil, fmt.Errorf("%w: sarvam realtime handshake %d", ErrAuth, status)
		}
		return nil, fmt.Errorf("stt: sarvam realtime dial: %w", err)
	}
	ws.SetReadLimit(1 << 20)

	sessionCtx, sessionCancel := context.WithCancel(ctx)
	s := &sarvamLiveSession{
		ws:        ws,
		ctx:       sessionCtx,
		cancel:    sessionCancel,
		finals:    make(chan Result, 4),
		errs:      make(chan error, 4),
		done:      make(chan struct{}),
		ready:     make(chan struct{}),
		manualEnd: l.cfg.Endpointing == "manual",
	}
	go s.readPump()

	// session.begin carries the resolved config. Audio sent before it can be
	// dropped, so no caller may write a frame until this fires.
	select {
	case <-s.ready:
	case err := <-s.errs:
		s.Close()
		return nil, err
	case <-time.After(l.cfg.DialTimeout):
		s.Close()
		return nil, fmt.Errorf("stt: sarvam realtime session.begin timed out")
	case <-s.done:
		return nil, fmt.Errorf("stt: sarvam realtime closed during handshake")
	}
	return s, nil
}

func (s *sarvamLiveSession) OnInterim(fn func(string)) {
	s.mu.Lock()
	s.interim = fn
	s.mu.Unlock()
}

// OnSpeech registers a callback for VAD start/end events. The audio gateway uses
// speech_start to cancel the speaking turn (barge-in).
func (s *sarvamLiveSession) OnSpeech(fn func(start bool)) {
	s.mu.Lock()
	s.onSpeech = fn
	s.mu.Unlock()
}

// OnFinal registers a callback for each finalized utterance. Unlike Finish,
// which collects a whole turn, this fires as transcripts arrive, which is what a
// continuous conversation needs.
func (s *sarvamLiveSession) OnFinal(fn func(Result)) {
	s.mu.Lock()
	s.onFinal = fn
	s.mu.Unlock()
}

// OnEvent registers a raw tap on every server message. The harness uses it to
// show the protocol; production code uses the typed callbacks.
func (s *sarvamLiveSession) OnEvent(fn func(raw []byte)) {
	s.mu.Lock()
	s.onEvent = fn
	s.mu.Unlock()
}

func (s *sarvamLiveSession) Language() string {
	s.lastMu.Lock()
	defer s.lastMu.Unlock()
	return s.language
}

func (s *sarvamLiveSession) WritePCM(pcm []int16) error {
	if len(pcm) == 0 {
		return nil
	}
	raw := make([]byte, len(pcm)*2)
	for i, v := range pcm {
		raw[i*2] = byte(v)
		raw[i*2+1] = byte(uint16(v) >> 8)
	}
	for len(raw) > 0 {
		n := len(raw)
		if n > maxLiveFrame {
			n = maxLiveFrame
		}
		if err := s.writeJSON(map[string]any{
			"event": "audio_input",
			"audio": base64.StdEncoding.EncodeToString(raw[:n]),
		}); err != nil {
			return err
		}
		raw = raw[n:]
	}
	return nil
}

// Finish ends the utterance and returns the finalized transcript.
//
// A single spoken turn can produce several finals: VAD closes the turn at every
// pause longer than silence_duration_ms. They are collected and joined, so the
// caller sees one transcript per turn rather than one per phrase.
func (s *sarvamLiveSession) Finish() (Result, error) {
	if s.endpointingManual() {
		_ = s.writeJSON(map[string]any{"event": "speech_end"})
		_ = s.writeJSON(map[string]any{"event": "flush"})
	} else {
		// Under VAD the server closes the turn after silence_duration_ms of
		// silence. A microphone provides that naturally; a file does not.
		silence := make([]int16, 1600) // 100 ms
		for i := 0; i < 8; i++ {       // 800 ms, comfortably over the setting
			if err := s.WritePCM(silence); err != nil {
				break
			}
		}
	}

	const (
		overall = 30 * time.Second
		gap     = 900 * time.Millisecond
	)

	overallTimer := time.NewTimer(overall)
	defer overallTimer.Stop()
	gapTimer := time.NewTimer(gap)
	defer gapTimer.Stop()

	var (
		parts    []string
		language string
		conf     float64
	)

	for {
		select {
		case res := <-s.finals:
			if res.Text != "" {
				parts = append(parts, res.Text)
			}
			if res.Language != "" {
				language = res.Language
				conf = res.Confidence
			}
			if !gapTimer.Stop() {
				select {
				case <-gapTimer.C:
				default:
				}
			}
			gapTimer.Reset(gap)

		case <-gapTimer.C:
			if len(parts) == 0 {
				continue
			}
			return Result{
				Text:       strings.Join(parts, " "),
				Language:   language,
				Confidence: conf,
				Provider:   "sarvam-live",
			}, nil

		case err := <-s.errs:
			return Result{}, err

		case <-overallTimer.C:
			if len(parts) > 0 {
				return Result{Text: strings.Join(parts, " "), Language: language, Confidence: conf, Provider: "sarvam-live"}, nil
			}
			return Result{}, fmt.Errorf("stt: sarvam realtime final timed out")

		case <-s.done:
			if len(parts) > 0 {
				return Result{Text: strings.Join(parts, " "), Language: language, Confidence: conf, Provider: "sarvam-live"}, nil
			}
			return Result{}, fmt.Errorf("stt: sarvam realtime session closed before a final transcript")
		}
	}
}

// StartUtterance signals the beginning of speech in manual endpointing mode.
func (s *sarvamLiveSession) StartUtterance() error {
	if !s.endpointingManual() {
		return nil
	}
	return s.writeJSON(map[string]any{"event": "speech_start"})
}

// UpdatePrompt refreshes the free-text context hint mid-session. This is the only
// vocabulary-adjacent update the socket accepts; keyterms are connection-scoped.
func (s *sarvamLiveSession) UpdatePrompt(prompt string) error {
	return s.writeJSON(map[string]any{"event": "config.update", "prompt": prompt})
}

// Errors exposes the fatal read/vendor errors so the gateway can redial.
func (s *sarvamLiveSession) Errors() <-chan error { return s.errs }

func (s *sarvamLiveSession) Close() {
	s.closeOnce.Do(func() {
		_ = s.writeJSON(map[string]any{"event": "end"})
		s.cancel()
		_ = s.ws.Close(websocket.StatusNormalClosure, "")
	})
}

func (s *sarvamLiveSession) endpointingManual() bool { return s.manualEnd }

func (s *sarvamLiveSession) writeJSON(v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), 5*time.Second)
	defer cancel()
	return s.ws.Write(ctx, websocket.MessageText, payload)
}

// flexFloat accepts both `1.0` and `"1.0"`. Sarvam's schema documents these
// fields as strings but the wire sometimes carries numbers; a strict string
// field makes json.Unmarshal fail and silently drops the whole event, including
// the transcript it carries.
type flexFloat float64

func (f *flexFloat) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil // unknown shape: leave zero, never drop the event
	}
	*f = flexFloat(v)
	return nil
}

type sarvamEvent struct {
	Event              string    `json:"event"`
	Text               string    `json:"text"`
	Language           string    `json:"language"`
	LanguageConfidence flexFloat `json:"language_confidence"`
	Code               string    `json:"code"`
	Message            string    `json:"message"`
	IsFatal            bool      `json:"is_fatal"`
	UtteranceIdx       int       `json:"utterance_idx"`
}

func (s *sarvamLiveSession) readPump() {
	defer close(s.done)
	for {
		_, data, err := s.ws.Read(s.ctx)
		if err != nil {
			if s.ctx.Err() == nil {
				select {
				case s.errs <- fmt.Errorf("stt: sarvam realtime read: %w", err):
				default:
				}
			}
			return
		}

		s.mu.Lock()
		rawTap := s.onEvent
		s.mu.Unlock()
		if rawTap != nil {
			rawTap(append([]byte(nil), data...))
		}

		var ev sarvamEvent
		if err := json.Unmarshal(data, &ev); err != nil {
			continue
		}

		switch ev.Event {
		case "session.begin":
			s.readyOnce.Do(func() { close(s.ready) })
		case "transcript.partial":
			s.mu.Lock()
			fn := s.interim
			s.mu.Unlock()
			if fn != nil && ev.Text != "" {
				fn(ev.Text)
			}
		case "transcript.final":
			conf := float64(ev.LanguageConfidence)
			s.setLanguage(ev.Language)
			res := Result{
				Text:       strings.TrimSpace(ev.Text),
				Language:   NormalizeLanguage(ev.Language),
				Confidence: conf,
				Provider:   "sarvam-live",
			}
			s.mu.Lock()
			fn := s.onFinal
			s.mu.Unlock()
			if fn != nil {
				fn(res)
			}
			select {
			case s.finals <- res:
			default:
			}
		case "vad.speech_start", "vad.speech_end":
			s.mu.Lock()
			fn := s.onSpeech
			s.mu.Unlock()
			if fn != nil {
				fn(ev.Event == "vad.speech_start")
			}
		case "error":
			err := fmt.Errorf("stt: sarvam realtime %s: %s", ev.Code, ev.Message)
			if ev.Code == "invalid_subscription_key" {
				err = fmt.Errorf("%w: %s", ErrAuth, ev.Message)
			}
			if ev.IsFatal {
				select {
				case s.errs <- err:
				default:
				}
				return
			}
		case "session.end":
			return
		}
	}
}

func (s *sarvamLiveSession) setLanguage(language string) {
	if language == "" {
		return
	}
	s.lastMu.Lock()
	s.language = language
	s.lastMu.Unlock()
}

// compactKeyterms deduplicates, trims and caps the list. Sarvam accepts keyterms
// on the connection only, so this is the whole vocabulary the session will use.
func compactKeyterms(in []string, max int) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, term := range in {
		term = strings.TrimSpace(term)
		if len(term) < 2 {
			continue
		}
		key := strings.ToLower(term)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, term)
		if len(out) >= max {
			break
		}
	}
	return out
}
