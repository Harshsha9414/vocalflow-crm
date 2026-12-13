// Package stt is the speech-to-text boundary. Sarvam is the only provider:
// batch recognition for the one-shot turn path today, and the streaming socket
// for the conversational path. Nothing else is wired in.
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
	case LanguageHinglish, "hi-en", "multi", "unknown":
		return LanguageHinglish
	default:
		return LanguageEnglish
	}
}

type Request struct {
	PCM        []int16
	SampleRate int
	Language   string
	// Keyterms biases the recogniser toward shop vocabulary (item and customer
	// names). The batch endpoint ignores them; the streaming session will use
	// them so "gehu" does not arrive as "gheeun".
	Keyterms []string
}

type Result struct {
	Text       string
	Language   string
	Confidence float64
	Provider   string
}

// Transcriber is deliberately narrow: one utterance in, one transcript out.
type Transcriber interface {
	Transcribe(ctx context.Context, req Request) (Result, error)
	Close()
}

// LiveSession is one streaming transcription turn: audio is written as it is
// captured and a finalized transcript completes the turn. The conversational
// path uses this; the one-shot path uses Transcriber.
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

// FinalListener is implemented by live sessions that deliver each finalized
// utterance as it arrives, rather than only when the turn is closed. A
// continuous conversation needs this; the turn-based path uses Finish.
type FinalListener interface {
	OnFinal(func(Result))
}

// ErrorReporter is implemented by live sessions that can hand a fatal read or
// vendor error to the gateway so it can redial instead of hanging.
type ErrorReporter interface {
	Errors() <-chan error
}

// LiveTranscriber is a Transcriber that can also stream.
type LiveTranscriber interface {
	Transcriber
	DialLive(ctx context.Context, req Request) (LiveSession, error)
}

// Disabled is used when no speech key is configured. Every turn fails with a
// clear ErrUnavailable instead of a network timeout.
type Disabled struct {
	Reason string
}

func (d Disabled) Transcribe(context.Context, Request) (Result, error) {
	return Result{}, ErrUnavailable
}

func (d Disabled) Close() {}
