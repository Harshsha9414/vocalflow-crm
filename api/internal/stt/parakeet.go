//go:build cgo

package stt

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/v2/sherpa_onnx"
)

// Parakeet wraps NVIDIA Parakeet TDT 0.6B (int8 ONNX). It is English-only and
// runs in-process on CPU. It is dramatically more accurate than Moonshine Tiny
// on names and Indian-accented English, at the cost of a larger model.
//
// A single recogniser is held and Transcribe is serialised: at pilot scale
// that bounds CPU use instead of letting concurrent turns thrash the cores.
type Parakeet struct {
	mu  sync.Mutex
	rec *sherpa.OfflineRecognizer
}

func NewParakeet(modelDir string, threads int) (*Parakeet, error) {
	required := []string{
		filepath.Join(modelDir, "encoder.int8.onnx"),
		filepath.Join(modelDir, "decoder.int8.onnx"),
		filepath.Join(modelDir, "joiner.int8.onnx"),
		filepath.Join(modelDir, "tokens.txt"),
	}
	for _, p := range required {
		if _, err := os.Stat(p); err != nil {
			return nil, fmt.Errorf("stt: missing model file %s: %w", p, err)
		}
	}

	if threads < 1 {
		threads = 2
	}

	cfg := sherpa.OfflineRecognizerConfig{}
	cfg.ModelConfig.Transducer = sherpa.OfflineTransducerModelConfig{
		Encoder: required[0],
		Decoder: required[1],
		Joiner:  required[2],
	}
	cfg.ModelConfig.Tokens = required[3]
	cfg.ModelConfig.ModelType = "nemo_transducer"
	cfg.ModelConfig.NumThreads = threads
	cfg.ModelConfig.Provider = "cpu"
	cfg.DecodingMethod = "greedy_search"

	rec := sherpa.NewOfflineRecognizer(&cfg)
	if rec == nil {
		return nil, errors.New("stt: parakeet initialisation failed")
	}

	return &Parakeet{rec: rec}, nil
}

func (p *Parakeet) Transcribe(_ context.Context, req Request) (Result, error) {
	language := NormalizeLanguage(req.Language)
	if language != LanguageEnglish {
		return Result{}, ErrLanguageUnsupported
	}
	if req.SampleRate != 16000 {
		return Result{}, fmt.Errorf("stt: expected 16kHz mono, got %d", req.SampleRate)
	}
	if len(req.PCM) < 1600 { // 100ms
		return Result{}, ErrNoSpeech
	}

	samples := make([]float32, len(req.PCM))
	for i, s := range req.PCM {
		samples[i] = float32(s) / 32768.0
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	stream := sherpa.NewOfflineStream(p.rec)
	if stream == nil {
		return Result{}, errors.New("stt: could not create stream")
	}
	defer sherpa.DeleteOfflineStream(stream)

	stream.AcceptWaveform(req.SampleRate, samples)
	p.rec.Decode(stream)

	text := strings.TrimSpace(stream.GetResult().Text)
	if text == "" {
		return Result{}, ErrNoSpeech
	}
	return Result{Text: text, Language: LanguageEnglish, Confidence: 0, Provider: "parakeet"}, nil
}

// Warmup pays the graph-allocation cost before the first real utterance. The
// output is discarded; on silence the model may emit nothing or a stray token.
func (p *Parakeet) Warmup() {
	silence := make([]int16, 8000) // 0.5s
	_, _ = p.Transcribe(context.Background(), Request{PCM: silence, SampleRate: 16000, Language: LanguageEnglish})
}

func (p *Parakeet) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.rec != nil {
		sherpa.DeleteOfflineRecognizer(p.rec)
		p.rec = nil
	}
}
