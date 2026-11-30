package stt

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Deepgram is the preferred remote recogniser when its key is configured.
// Nova-3 with language=multi handles Hindi/English code-switching, which is the
// normal way a Tier-2/3 shop owner speaks.
type Deepgram struct {
	apiKey  string
	model   string
	client  *http.Client
	baseURL string
}

func NewDeepgram(apiKey, model string) *Deepgram {
	if strings.TrimSpace(model) == "" {
		model = "nova-3"
	}
	return &Deepgram{
		apiKey:  apiKey,
		model:   model,
		client:  &http.Client{Timeout: 15 * time.Second},
		baseURL: "https://api.deepgram.com/v1/listen",
	}
}

type deepgramResponse struct {
	Results struct {
		Channels []struct {
			Alternatives []struct {
				Transcript string   `json:"transcript"`
				Confidence float64  `json:"confidence"`
				Languages  []string `json:"languages"`
			} `json:"alternatives"`
		} `json:"channels"`
	} `json:"results"`
}

// Validate performs a tiny pre-recorded request so a revoked or mistyped key is
// discovered at startup, not on the shop owner's first sale. A 400 response
// still proves the credentials are accepted; only 401/403 mark the key bad.
func (d *Deepgram) Validate(ctx context.Context) error {
	if strings.TrimSpace(d.apiKey) == "" {
		return ErrUnavailable
	}
	q := url.Values{}
	q.Set("model", d.model)
	q.Set("language", "en")
	silence := make([]int16, 6400) // 0.4s
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		d.baseURL+"?"+q.Encode(), bytes.NewReader(encodeWAV(silence, 16000)))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Authorization", "Token "+d.apiKey)
	httpReq.Header.Set("Content-Type", "audio/wav")
	res, err := d.client.Do(httpReq)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return fmt.Errorf("%w: deepgram status %d", ErrAuth, res.StatusCode)
	}
	return nil
}

func (d *Deepgram) Transcribe(ctx context.Context, req Request) (Result, error) {
	if strings.TrimSpace(d.apiKey) == "" {
		return Result{}, ErrUnavailable
	}
	if len(req.PCM) < 1600 {
		return Result{}, ErrNoSpeech
	}

	q := url.Values{}
	q.Set("model", d.model)
	q.Set("smart_format", "true")
	q.Set("punctuate", "true")
	q.Set("numerals", "true")

	// The shop floor is always mixed: the owner picks a language and then
	// switches mid-sentence anyway. So every turn uses Nova-3 multilingual
	// auto-detect (`language=multi` + en/hi hints) regardless of the selected
	// language. The selection only steers the UI and the cleanup language
	// hint; it never constrains recognition. Note that `language_hint` is
	// ignored unless `language=multi`.
	q.Set("language", "multi")
	q.Add("language_hint", "en")
	q.Add("language_hint", "hi")

	// Domain keyterms: without them "stock" becomes "stalk" and "Gehu"
	// becomes "Gheeun". Plain terms only, no weights (Nova-3 keyterm syntax).
	seen := map[string]bool{}
	for _, term := range req.Keyterms {
		term = strings.TrimSpace(term)
		if term == "" || seen[strings.ToLower(term)] || len(term) > 60 {
			continue
		}
		if len(q["keyterm"]) >= 90 {
			break
		}
		seen[strings.ToLower(term)] = true
		q.Add("keyterm", term)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		d.baseURL+"?"+q.Encode(), bytes.NewReader(encodeWAV(req.PCM, req.SampleRate)))
	if err != nil {
		return Result{}, err
	}
	httpReq.Header.Set("Authorization", "Token "+d.apiKey)
	httpReq.Header.Set("Content-Type", "audio/wav")

	res, err := d.client.Do(httpReq)
	if err != nil {
		return Result{}, fmt.Errorf("stt: deepgram request: %w", err)
	}
	defer res.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
			return Result{}, fmt.Errorf("%w: deepgram status %d: %s", ErrAuth, res.StatusCode, truncate(string(raw), 200))
		}
		return Result{}, fmt.Errorf("stt: deepgram status %d: %s", res.StatusCode, truncate(string(raw), 200))
	}

	var out deepgramResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return Result{}, fmt.Errorf("stt: deepgram decode: %w", err)
	}
	if len(out.Results.Channels) == 0 || len(out.Results.Channels[0].Alternatives) == 0 {
		return Result{}, ErrNoSpeech
	}
	alt := out.Results.Channels[0].Alternatives[0]
	text := strings.TrimSpace(alt.Transcript)
	if text == "" {
		return Result{}, ErrNoSpeech
	}

	language := NormalizeLanguage(req.Language)
	if len(alt.Languages) > 0 {
		language = NormalizeLanguage(alt.Languages[0])
	}
	return Result{Text: text, Language: language, Confidence: alt.Confidence, Provider: "deepgram"}, nil
}

func (d *Deepgram) Close() {}
