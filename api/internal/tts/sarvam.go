// Package tts is the speech-output boundary. Sarvam bulbul is the only
// provider: a persistent WebSocket that accepts text as it is generated and
// returns audio in sentence-sized chunks.
package tts

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	// DefaultSarvamURL is the streaming synthesis endpoint.
	DefaultSarvamURL = "wss://api.sarvam.ai/text-to-speech/ws"
	// DefaultSarvamModel is the low-latency conversational model. Its voices are
	// persona IDs ("simran_en_customer"), not the v3 short names.
	DefaultSarvamModel = "bulbul:v4-flash"
	// DefaultSpeaker is an English-Hinglish conversational persona.
	DefaultSpeaker = "simran_en_customer"
)

// Options configures one synthesis session. Locale must match the text: a
// Hinglish reply is sent as hi-IN so the voice pronounces Devanagari natively.
type Options struct {
	Language       string // hi-IN | en-IN
	Speaker        string
	SampleRate     int    // 8000, 16000, 22050, 24000
	Codec          string // linear16 for browser playback
	MinBufferSize  int
	MaxChunkLength int
	Preprocessing  bool
	DialTimeout    time.Duration
}

func (o Options) normalised() Options {
	if o.Language == "" {
		o.Language = "hi-IN"
	}
	if o.Speaker == "" {
		o.Speaker = DefaultSpeaker
	}
	if o.SampleRate == 0 {
		o.SampleRate = 16000
	}
	if o.Codec == "" {
		o.Codec = "linear16"
	}
	// The server rejects anything below these floors: 30 and 50.
	if o.MinBufferSize < 30 {
		o.MinBufferSize = 50
	}
	if o.MaxChunkLength < 50 {
		o.MaxChunkLength = 150
	}
	if o.DialTimeout == 0 {
		o.DialTimeout = 10 * time.Second
	}
	return o
}

// Chunk is one piece of synthesized audio.
type Chunk struct {
	ContentType string
	Codec       string
	Data        []byte
}

type Client struct {
	apiKey string
	url    string
	model  string
}

func NewClient(apiKey, model string) *Client {
	return NewClientWithURL(apiKey, model, "")
}

// NewClientWithURL overrides the endpoint. The gateway tests point it at a local
// socket so the full loop can be verified without the vendor.
func NewClientWithURL(apiKey, model, endpoint string) *Client {
	if strings.TrimSpace(model) == "" {
		model = DefaultSarvamModel
	}
	if strings.TrimSpace(endpoint) == "" {
		endpoint = DefaultSarvamURL
	}
	return &Client{apiKey: apiKey, url: endpoint, model: model}
}

func (c *Client) Available() bool { return c != nil && strings.TrimSpace(c.apiKey) != "" }
func (c *Client) Model() string   { return c.model }

type Session struct {
	ws     *websocket.Conn
	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	onAudio func(Chunk)

	finals chan struct{}
	errs   chan error
	done   chan struct{}

	closeOnce sync.Once
}

// Dial opens the socket and sends the required config message. Every failure
// here is fatal for the turn: speech output is a convenience, not a
// correctness path, so the caller degrades to text.
func (c *Client) Dial(ctx context.Context, opts Options) (*Session, error) {
	if !c.Available() {
		return nil, fmt.Errorf("tts: SARVAM_API_KEY is not set")
	}
	o := opts.normalised()

	q := url.Values{}
	q.Set("model", c.model)
	q.Set("send_completion_event", "true")

	dialCtx, cancel := context.WithTimeout(ctx, o.DialTimeout)
	defer cancel()

	ws, resp, err := websocket.Dial(dialCtx, c.url+"?"+q.Encode(), &websocket.DialOptions{
		HTTPHeader: http.Header{"Api-Subscription-Key": []string{c.apiKey}},
	})
	if err != nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		return nil, fmt.Errorf("tts: sarvam dial (status %d): %w", status, err)
	}
	ws.SetReadLimit(8 << 20)

	sessionCtx, sessionCancel := context.WithCancel(ctx)
	s := &Session{
		ws:     ws,
		ctx:    sessionCtx,
		cancel: sessionCancel,
		finals: make(chan struct{}, 8),
		errs:   make(chan error, 4),
		done:   make(chan struct{}),
	}

	if err := s.writeJSON(map[string]any{
		"type": "config",
		"data": map[string]any{
			"language_code":        o.Language,
			"speaker":              o.Speaker,
			"speech_sample_rate":   strconv.Itoa(o.SampleRate),
			"output_audio_codec":   o.Codec,
			"min_buffer_size":      o.MinBufferSize,
			"max_chunk_length":     o.MaxChunkLength,
			"enable_preprocessing": o.Preprocessing,
		},
	}); err != nil {
		sessionCancel()
		_ = ws.Close(websocket.StatusNormalClosure, "config failed")
		return nil, err
	}

	go s.readPump()
	return s, nil
}

func (s *Session) OnAudio(fn func(Chunk)) {
	s.mu.Lock()
	s.onAudio = fn
	s.mu.Unlock()
}

func (s *Session) SendText(text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	return s.writeJSON(map[string]any{"type": "text", "data": map[string]any{"text": text}})
}

// Flush asks the server to synthesize whatever is buffered. It does not cancel
// audio already being produced: there is no documented cancel frame, so an
// interruption closes the session (or swaps to a spare).
func (s *Session) Flush() error { return s.writeJSON(map[string]any{"type": "flush"}) }

// Ping keeps an idle socket alive; the server closes after 60 s of silence.
func (s *Session) Ping() error { return s.writeJSON(map[string]any{"type": "ping"}) }

// Done closes when the read pump exits (socket closed or fatally errored).
// Owners of pooled sessions use it to avoid handing a dead socket to a turn.
func (s *Session) Done() <-chan struct{} { return s.done }

// WaitFinal blocks until the completion event for the last flush arrives.
func (s *Session) WaitFinal(ctx context.Context, timeout time.Duration) error {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case <-s.finals:
			return nil
		case err := <-s.errs:
			return err
		case <-timer.C:
			return fmt.Errorf("tts: timed out waiting for the final audio chunk")
		case <-s.done:
			return fmt.Errorf("tts: socket closed before synthesis completed")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (s *Session) Close() {
	s.closeOnce.Do(func() {
		s.cancel()
		_ = s.ws.Close(websocket.StatusNormalClosure, "")
	})
}

func (s *Session) writeJSON(v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), 5*time.Second)
	defer cancel()
	return s.ws.Write(ctx, websocket.MessageText, payload)
}

type serverMessage struct {
	Type string `json:"type"`
	Data struct {
		Audio       string `json:"audio"`
		ContentType string `json:"content_type"`
		EventType   string `json:"event_type"`
		Message     string `json:"message"`
		Code        int    `json:"code"`
	} `json:"data"`
}

func (s *Session) readPump() {
	defer close(s.done)
	for {
		_, data, err := s.ws.Read(s.ctx)
		if err != nil {
			if s.ctx.Err() == nil {
				select {
				case s.errs <- fmt.Errorf("tts: read: %w", err):
				default:
				}
			}
			return
		}

		var msg serverMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}

		switch msg.Type {
		case "audio":
			raw, err := base64.StdEncoding.DecodeString(msg.Data.Audio)
			if err != nil {
				continue
			}
			s.mu.Lock()
			fn := s.onAudio
			s.mu.Unlock()
			if fn != nil {
				fn(Chunk{ContentType: msg.Data.ContentType, Codec: "linear16", Data: raw})
			}
		case "event":
			if msg.Data.EventType == "final" {
				select {
				case s.finals <- struct{}{}:
				default:
				}
			}
		case "error":
			err := fmt.Errorf("tts: sarvam %d: %s", msg.Data.Code, msg.Data.Message)
			select {
			case s.errs <- err:
			default:
			}
			return
		}
	}
}

// Default speakers. One persona covers Hindi and Hinglish so the assistant's
// identity does not change when the owner drops an English word into a Hindi
// sentence. Both are overridable by environment.
const (
	DefaultSpeakerHI = "sanchita_hi_assistant"
	DefaultSpeakerEN = "simran_en_customer"
)

// SpeakerForLanguage picks the persona for a turn's dominant language. A pure
// English turn gets the English persona; Hindi and Hinglish share one voice.
func SpeakerForLanguage(language string) string {
	switch strings.ToLower(strings.TrimSpace(language)) {
	case "en", "en-in", "english":
		return envOr("SARVAM_TTS_SPEAKER_EN", DefaultSpeakerEN)
	default:
		return envOr("SARVAM_TTS_SPEAKER_HI", DefaultSpeakerHI)
	}
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
