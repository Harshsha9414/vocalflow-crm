package stt

import (
	"context"
	"errors"
	"strings"
)

var (
	ErrUnavailable         = errors.New("stt: provider unavailable")
	ErrNoSpeech            = errors.New("stt: no speech detected")
	ErrLanguageUnsupported = errors.New("stt: language not supported by this provider")
	ErrAuth                = errors.New("stt: invalid credentials")
)

const (
	LanguageEnglish  = "en"
	LanguageHindi    = "hi"
	LanguageHinglish = "hinglish"
)

func NormalizeLanguage(language string) string {
	switch strings.ToLower(strings.TrimSpace(language)) {
	case LanguageHindi, "hi-in":
		return LanguageHindi
	case LanguageHinglish, "hi-en", "multi":
		return LanguageHinglish
	default:
		return LanguageEnglish
	}
}

type Request struct {
	PCM        []int16
	SampleRate int
	Language   string
	// Keyterms biases the recogniser toward shop vocabulary (item and
	// customer names). Streaming (Google Live) and Deepgram Nova-3 use them;
	// other providers ignore the field.
	Keyterms []string
}

type Result struct {
	Text       string
	Language   string
	Confidence float64
	Provider   string
}

// Transcriber is deliberately narrow: one utterance in, one transcript out.
// Providers that can stream additionally implement LiveTranscriber; the turn
// manager prefers a live session and falls back to this one-shot path.
type Transcriber interface {
	Transcribe(ctx context.Context, req Request) (Result, error)
	Close()
}

type Disabled struct {
	Reason string
}

func (d Disabled) Transcribe(context.Context, Request) (Result, error) {
	return Result{}, ErrUnavailable
}

func (d Disabled) Close() {}

// Fallback keeps a remote provider as the first choice and a local recogniser
// as a safety net. A bad key, a provider outage or a network failure must not
// make the shop owner unable to record a sale.
type Fallback struct {
	Primary    Transcriber
	Secondary  Transcriber
	OnFallback func(error)
}

func (f *Fallback) Transcribe(ctx context.Context, req Request) (Result, error) {
	res, err := f.Primary.Transcribe(ctx, req)
	if err == nil {
		return res, nil
	}
	if errors.Is(err, ErrNoSpeech) || errors.Is(err, ErrLanguageUnsupported) {
		return res, err
	}
	if f.Secondary == nil {
		return res, err
	}
	local, localErr := f.Secondary.Transcribe(ctx, req)
	if localErr == nil {
		if f.OnFallback != nil {
			f.OnFallback(err)
		}
		return local, nil
	}
	return res, err
}

// DialLive opens a streaming session on the primary provider when it
// supports live transcription. The secondary stays available for the
// one-shot fallback path.
func (f *Fallback) DialLive(ctx context.Context, req Request) (LiveSession, error) {
	if lt, ok := f.Primary.(LiveTranscriber); ok {
		return lt.DialLive(ctx, req)
	}
	return nil, ErrUnavailable
}

func (f *Fallback) Close() {
	if f.Primary != nil {
		f.Primary.Close()
	}
	if f.Secondary != nil {
		f.Secondary.Close()
	}
}
