package stt

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
)

// DefaultSarvamModel is the current batch transcription model. saarika:v2 was
// retired by Sarvam; the API rejects it with a deprecation error. The streaming
// session for the conversational path is a separate implementation, so this
// model only covers the one-shot turn.
const DefaultSarvamModel = "saaras:v4"

// Sarvam is the Indian-language path: Hindi, English and Hinglish. It is called
// per utterance (not true streaming) in the MVP; partials are a later
// optimisation, and the interface is shaped so they can be added without
// touching the turn manager.
type Sarvam struct {
	apiKey  string
	model   string
	client  *http.Client
	baseURL string
}

func NewSarvam(apiKey, model string) *Sarvam {
	if strings.TrimSpace(model) == "" {
		model = DefaultSarvamModel
	}
	return &Sarvam{
		apiKey:  apiKey,
		model:   model,
		client:  &http.Client{Timeout: 15 * time.Second},
		baseURL: "https://api.sarvam.ai/speech-to-text",
	}
}

type sarvamResponse struct {
	Transcript   string `json:"transcript"`
	LanguageCode string `json:"language_code"`
}

func (s *Sarvam) Transcribe(ctx context.Context, req Request) (Result, error) {
	if s.apiKey == "" {
		return Result{}, ErrUnavailable
	}
	if len(req.PCM) < 1600 {
		return Result{}, ErrNoSpeech
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)

	part, err := mw.CreateFormFile("file", "utterance.wav")
	if err != nil {
		return Result{}, err
	}
	if _, err := part.Write(encodeWAV(req.PCM, req.SampleRate)); err != nil {
		return Result{}, err
	}
	_ = mw.WriteField("model", s.model)
	_ = mw.WriteField("language_code", sarvamLanguage(req.Language))
	if err := mw.Close(); err != nil {
		return Result{}, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL, &body)
	if err != nil {
		return Result{}, err
	}
	httpReq.Header.Set("api-subscription-key", s.apiKey)
	httpReq.Header.Set("Content-Type", mw.FormDataContentType())

	res, err := s.client.Do(httpReq)
	if err != nil {
		return Result{}, fmt.Errorf("stt: sarvam request: %w", err)
	}
	defer res.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return Result{}, fmt.Errorf("stt: sarvam status %d: %s", res.StatusCode, truncate(string(raw), 200))
	}

	var out sarvamResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return Result{}, fmt.Errorf("stt: sarvam decode: %w", err)
	}

	text := strings.TrimSpace(out.Transcript)
	if text == "" {
		return Result{}, ErrNoSpeech
	}
	return Result{Text: text, Language: NormalizeLanguage(out.LanguageCode), Confidence: 0, Provider: "sarvam"}, nil
}

func sarvamLanguage(language string) string {
	switch NormalizeLanguage(language) {
	case LanguageHindi:
		return "hi-IN"
	case LanguageHinglish:
		return "unknown"
	default:
		return "en-IN"
	}
}

func (s *Sarvam) Close() {}

func encodeWAV(pcm []int16, sampleRate int) []byte {
	const channels = 1
	const bitsPerSample = 16
	byteRate := sampleRate * channels * bitsPerSample / 8
	blockAlign := channels * bitsPerSample / 8
	dataSize := len(pcm) * 2

	buf := make([]byte, 44+dataSize)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:], uint32(36+dataSize))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:], 16)
	binary.LittleEndian.PutUint16(buf[20:], 1) // PCM
	binary.LittleEndian.PutUint16(buf[22:], channels)
	binary.LittleEndian.PutUint32(buf[24:], uint32(sampleRate))
	binary.LittleEndian.PutUint32(buf[28:], uint32(byteRate))
	binary.LittleEndian.PutUint16(buf[32:], uint16(blockAlign))
	binary.LittleEndian.PutUint16(buf[34:], bitsPerSample)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:], uint32(dataSize))

	for i, s := range pcm {
		binary.LittleEndian.PutUint16(buf[44+i*2:], uint16(s))
	}
	return buf
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
