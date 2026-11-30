package stt

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// LiveSession is one streaming transcription turn against the Gemini Live
// API. Audio chunks are sent as they are captured; interim hypotheses stream
// back while the owner is still speaking and a final transcript completes
// the turn.
type LiveSession interface {
	// WritePCM streams one chunk of 16kHz mono PCM16 audio.
	WritePCM(pcm []int16) error
	// OnInterim registers a callback for speculative partial transcripts.
	// It is invoked from the session read pump; implementations must be fast
	// and non-blocking.
	OnInterim(func(text string))
	// Finish ends the audio stream and waits for the final transcript.
	Finish() (Result, error)
	// Close releases the session. Idempotent.
	Close()
}

// LiveTranscriber is a Transcriber that can also stream.
type LiveTranscriber interface {
	Transcriber
	DialLive(ctx context.Context, req Request) (LiveSession, error)
}

// GoogleLive is the primary recogniser: Gemini Live API with the
// gemini-3.5-transcribe-live model. VERBATIM mode yields per-segment finals
// (SMART would return the cumulative session transcript, which breaks the
// per-turn pipeline). Language auto-detection handles Hindi/English
// code-switching; custom_vocabulary carries the shop keyterms.
type GoogleLive struct {
	apiKey  string
	model   string
	baseURL string
}

func NewGoogle(apiKey, model string) *GoogleLive {
	if strings.TrimSpace(model) == "" {
		model = "gemini-3.5-transcribe-live"
	}
	return &GoogleLive{
		apiKey:  apiKey,
		model:   model,
		baseURL: "wss://generativelanguage.googleapis.com/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent",
	}
}

func (g *GoogleLive) Validate(ctx context.Context) error {
	if strings.TrimSpace(g.apiKey) == "" {
		return ErrUnavailable
	}
	sess, err := g.DialLive(ctx, Request{PCM: nil, SampleRate: 16000})
	if err != nil {
		return err
	}
	sess.Close()
	return nil
}

// Transcribe is intentionally unsupported: this provider streams. Returning
// ErrUnavailable moves the fallback chain to the next provider.
func (g *GoogleLive) Transcribe(context.Context, Request) (Result, error) {
	return Result{}, ErrUnavailable
}

func (g *GoogleLive) Close() {}

// googleLiveSession implements LiveSession against one Live API websocket.
type googleLiveSession struct {
	ws       *websocket.Conn
	mu       sync.Mutex
	language string
	finals   []string
	finalCh  chan struct{}
	finErr   error
	once     sync.Once
	onInt    func(text string)
	ready    chan error
}

func (g *GoogleLive) DialLive(ctx context.Context, req Request) (LiveSession, error) {
	if strings.TrimSpace(g.apiKey) == "" {
		return nil, ErrUnavailable
	}
	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	ws, _, err := websocket.Dial(dialCtx, g.baseURL+"?key="+g.apiKey, nil)
	if err != nil {
		return nil, liveAuthOr(fmt.Errorf("stt: google live dial: %w", err))
	}

	s := &googleLiveSession{ws: ws, finalCh: make(chan struct{}), ready: make(chan error, 1)}
	setup := map[string]any{
		"setup": map[string]any{
			"model": "models/" + g.model,
			"generationConfig": map[string]any{
				"responseModalities": []string{"TEXT"},
			},
			"inputAudioTranscription": map[string]any{
				"languageCodes":    []string{},
				"customVocabulary": dedupeKeyterms(req.Keyterms),
				"mode":             "VERBATIM",
			},
		},
	}
	if err := ws.Write(dialCtx, websocket.MessageText, mustJSON(setup)); err != nil {
		_ = ws.Close(websocket.StatusInternalError, "setup write failed")
		return nil, fmt.Errorf("stt: google live setup: %w", err)
	}

	go s.pump()

	select {
	case err := <-s.ready:
		if err != nil {
			_ = ws.Close(websocket.StatusInternalError, "setup rejected")
			return nil, err
		}
		return s, nil
	case <-dialCtx.Done():
		_ = ws.Close(websocket.StatusInternalError, "setup timeout")
		return nil, fmt.Errorf("stt: google live setup timeout: %w", dialCtx.Err())
	}
}

func (s *googleLiveSession) OnInterim(fn func(text string)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onInt = fn
}

// pump reads server messages until the connection ends. The first message
// must be setupComplete; afterwards interim hypotheses invoke the callback
// and finalized transcripts accumulate for Finish.
func (s *googleLiveSession) pump() {
	setupDone := false
	for {
		_, raw, err := s.ws.Read(context.Background())
		if err != nil {
			s.finishWith("", err)
			s.signalReady(fmt.Errorf("stt: google live read: %w", err))
			return
		}
		var msg map[string]any
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}
		if _, ok := msg["setupComplete"]; ok {
			if !setupDone {
				setupDone = true
				s.signalReady(nil)
			}
			continue
		}
		if !setupDone {
			continue
		}
		sc, _ := msg["serverContent"].(map[string]any)
		if sc == nil {
			continue
		}
		for _, key := range []string{"interimInputTranscription", "interim_input_transcription"} {
			if interim, _ := sc[key].(map[string]any); interim != nil {
				if text, _ := interim["text"].(string); strings.TrimSpace(text) != "" {
					s.emitInterim(strings.TrimSpace(text))
				}
			}
		}
		for _, key := range []string{"inputTranscription", "input_transcription"} {
			if fin, _ := sc[key].(map[string]any); fin != nil {
				text, _ := fin["text"].(string)
				language, _ := fin["languageCode"].(string)
				if language == "" {
					language, _ = fin["language_code"].(string)
				}
				if strings.TrimSpace(text) != "" {
					s.addFinal(strings.TrimSpace(text), language)
					continue
				}
			}
		}
		if _, ok := sc["turnComplete"]; ok {
			s.finishWith("", nil)
			return
		}
	}
}

func (s *googleLiveSession) signalReady(err error) {
	select {
	case s.ready <- err:
	default:
	}
}

func (s *googleLiveSession) emitInterim(text string) {
	s.mu.Lock()
	fn := s.onInt
	s.mu.Unlock()
	if fn != nil {
		fn(text)
	}
}

func (s *googleLiveSession) addFinal(text, language string) {
	s.mu.Lock()
	s.finals = append(s.finals, text)
	if s.language == "" && language != "" {
		s.language = language
	}
	s.mu.Unlock()
}

func (s *googleLiveSession) finishWith(_ string, err error) {
	s.mu.Lock()
	if err != nil && s.finErr == nil {
		s.finErr = err
	}
	s.mu.Unlock()
	s.once.Do(func() { close(s.finalCh) })
}

func (s *googleLiveSession) WritePCM(pcm []int16) error {
	if len(pcm) == 0 {
		return nil
	}
	raw := make([]byte, len(pcm)*2)
	for i, v := range pcm {
		binary.LittleEndian.PutUint16(raw[i*2:], uint16(v))
	}
	msg := map[string]any{
		"realtimeInput": map[string]any{
			"audio": map[string]any{
				"data":     base64.StdEncoding.EncodeToString(raw),
				"mimeType": "audio/pcm;rate=16000",
			},
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.ws.Write(ctx, websocket.MessageText, mustJSON(msg)); err != nil {
		return fmt.Errorf("stt: google live write: %w", err)
	}
	return nil
}

// Finish ends the audio stream and waits for the finalized transcript.
func (s *googleLiveSession) Finish() (Result, error) {
	end := map[string]any{"realtimeInput": map[string]any{"audioStreamEnd": true}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = s.ws.Write(ctx, websocket.MessageText, mustJSON(end))
	cancel()

	wait, waitCancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer waitCancel()
	select {
	case <-s.finalCh:
	case <-wait.Done():
		return Result{}, fmt.Errorf("stt: google live: no final transcript")
	}

	s.mu.Lock()
	finals := append([]string(nil), s.finals...)
	finErr := s.finErr
	s.mu.Unlock()

	text := strings.TrimSpace(strings.Join(finals, " "))
	if text == "" {
		if finErr != nil {
			return Result{}, liveAuthOr(fmt.Errorf("stt: google live: %w", finErr))
		}
		return Result{}, ErrNoSpeech
	}
	s.mu.Lock()
	language := s.language
	s.mu.Unlock()
	return Result{Text: text, Language: NormalizeLanguage(language), Provider: "google"}, nil
}

func (s *googleLiveSession) Close() {
	s.once.Do(func() { close(s.finalCh) })
	_ = s.ws.Close(websocket.StatusNormalClosure, "turn done")
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("{}")
	}
	return b
}

func dedupeKeyterms(terms []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(terms))
	for _, t := range terms {
		t = strings.TrimSpace(t)
		if t == "" || len(t) > 60 || seen[strings.ToLower(t)] {
			continue
		}
		if len(out) >= 90 {
			break
		}
		seen[strings.ToLower(t)] = true
		out = append(out, t)
	}
	return out
}

func liveAuthOr(err error) error {
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "401") || strings.Contains(msg, "403") ||
		strings.Contains(msg, "api key") || strings.Contains(msg, "api_key") ||
		strings.Contains(msg, "unauthenticated") || strings.Contains(msg, "permission_denied") {
		return fmt.Errorf("%w: %s", ErrAuth, truncate(err.Error(), 200))
	}
	return err
}
