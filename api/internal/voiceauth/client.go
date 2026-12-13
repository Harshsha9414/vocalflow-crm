// Package voiceauth is a client for the speaker-verification microservice
// (1-to-1 voiceprint matching). It holds no state beyond the shared API key:
// the service keys voiceprints by user_id, and every caller passes the
// user_id it took from its own authenticated context.
package voiceauth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"vocalflow/api/internal/audio"
)

// Sentinel failures. Callers match with errors.Is; Error carries the
// service's user-facing detail where one exists and it is safe to show.
var (
	ErrUnauthorized = errors.New("voiceauth: invalid or missing API key")
	ErrNotEnrolled  = errors.New("voiceauth: user voiceprint not found")
	ErrTooShort     = errors.New("voiceauth: audio too short")
	ErrInvalidAudio = errors.New("voiceauth: invalid audio")
	ErrUnavailable  = errors.New("voiceauth: service unavailable")
)

// Error wraps a sentinel with the HTTP status and the service's detail
// message. The detail of a 401 is never retained: it must not reach logs.
type Error struct {
	Err    error
	Status int
	Detail string
}

func (e *Error) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("%v (status %d): %s", e.Err, e.Status, e.Detail)
	}
	return fmt.Sprintf("%v (status %d)", e.Err, e.Status)
}

func (e *Error) Unwrap() error { return e.Err }

// DetailOf returns the service detail carried by err, if any.
func DetailOf(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Detail
	}
	return ""
}

type EnrollResult struct {
	Status         string `json:"status"`
	UserID         string `json:"user_id"`
	ChunksAveraged int    `json:"chunks_averaged"`
}

type VerifyResult struct {
	Verified        bool    `json:"verified"`
	ActionAllowed   bool    `json:"action_allowed"`
	SimilarityScore float64 `json:"similarity_score"`
	ThresholdUsed   float64 `json:"threshold_used"`
	UserID          string  `json:"user_id"`
}

type HealthResult struct {
	Status        string `json:"status"`
	ModelLoaded   bool   `json:"model_loaded"`
	EnrolledUsers int    `json:"enrolled_users"`
}

const defaultTimeout = 6 * time.Second

type Client struct {
	baseURL      string
	apiKey       string
	threshold    float64
	hasThreshold bool
	http         *http.Client
}

// New builds a client with its own timeout-bounded HTTP client. A threshold
// of 0 (or outside (0,1]) means "omit it and let the service default apply".
func New(baseURL, apiKey string, threshold float64, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	c := &Client{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		apiKey:  apiKey,
		http:    &http.Client{Timeout: timeout},
	}
	if threshold > 0 && threshold <= 1 {
		c.threshold = threshold
		c.hasThreshold = true
	}
	return c
}

// Enroll stores (or overwrites) the voiceprint for userID from one recording.
// The filename keeps its original extension: the service converts by format.
func (c *Client) Enroll(ctx context.Context, userID string, audioData []byte, filename string) (EnrollResult, error) {
	var out EnrollResult
	if userID == "" || len(audioData) == 0 {
		return out, &Error{Err: ErrInvalidAudio}
	}
	if filename == "" {
		filename = "recording.webm"
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("user_id", userID); err != nil {
		return out, err
	}
	fw, err := mw.CreateFormFile("audios", filename)
	if err != nil {
		return out, err
	}
	if _, err := fw.Write(audioData); err != nil {
		return out, err
	}
	if err := mw.Close(); err != nil {
		return out, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/enroll", &body)
	if err != nil {
		return out, &Error{Err: ErrUnavailable}
	}
	req.Header.Set("X-API-Key", c.apiKey)
	req.Header.Set("Content-Type", mw.FormDataContentType())

	status, payload, err := c.do(req)
	if err != nil {
		return out, err
	}
	switch status {
	case http.StatusOK:
		if err := json.Unmarshal(payload, &out); err != nil {
			return out, &Error{Err: ErrUnavailable, Status: status}
		}
		return out, nil
	case http.StatusBadRequest:
		detail := detailOf(payload)
		kind := ErrInvalidAudio
		if tooShortDetail(detail) {
			kind = ErrTooShort
		}
		return out, &Error{Err: kind, Status: status, Detail: detail}
	case http.StatusUnauthorized:
		return out, &Error{Err: ErrUnauthorized, Status: status}
	default:
		return out, &Error{Err: ErrUnavailable, Status: status}
	}
}

// Verify checks raw 16 kHz mono PCM16 against userID's voiceprint. The PCM is
// wrapped in a WAV envelope here, as the gateway buffers bare PCM frames.
func (c *Client) Verify(ctx context.Context, userID string, pcm []byte) (VerifyResult, error) {
	var out VerifyResult
	if userID == "" || len(pcm) == 0 {
		return out, &Error{Err: ErrInvalidAudio}
	}
	wav := audio.EncodePCM16WAV(pcm, 16000)
	return c.verifyWAV(ctx, userID, wav)
}

func (c *Client) verifyWAV(ctx context.Context, userID string, wav []byte) (VerifyResult, error) {
	var out VerifyResult

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("user_id", userID); err != nil {
		return out, err
	}
	if c.hasThreshold {
		if err := mw.WriteField("threshold", strconv.FormatFloat(c.threshold, 'f', -1, 64)); err != nil {
			return out, err
		}
	}
	fw, err := mw.CreateFormFile("audio", "utterance.wav")
	if err != nil {
		return out, err
	}
	if _, err := fw.Write(wav); err != nil {
		return out, err
	}
	if err := mw.Close(); err != nil {
		return out, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/verify", &body)
	if err != nil {
		return out, &Error{Err: ErrUnavailable}
	}
	req.Header.Set("X-API-Key", c.apiKey)
	req.Header.Set("Content-Type", mw.FormDataContentType())

	status, payload, err := c.do(req)
	if err != nil {
		return out, err
	}
	switch status {
	case http.StatusOK:
		if err := json.Unmarshal(payload, &out); err != nil {
			return out, &Error{Err: ErrUnavailable, Status: status}
		}
		return out, nil
	case http.StatusBadRequest:
		detail := detailOf(payload)
		kind := ErrInvalidAudio
		if tooShortDetail(detail) {
			kind = ErrTooShort
		}
		return out, &Error{Err: kind, Status: status, Detail: detail}
	case http.StatusUnauthorized:
		return out, &Error{Err: ErrUnauthorized, Status: status}
	case http.StatusNotFound:
		return out, &Error{Err: ErrNotEnrolled, Status: status, Detail: detailOf(payload)}
	default:
		return out, &Error{Err: ErrUnavailable, Status: status}
	}
}

// Delete removes a user's voiceprint. A 404 means it is already gone, which
// is the state the caller wants, so it counts as success.
func (c *Client) Delete(ctx context.Context, userID string) error {
	if userID == "" {
		return &Error{Err: ErrInvalidAudio}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete,
		c.baseURL+"/users/"+url.PathEscape(userID), nil)
	if err != nil {
		return &Error{Err: ErrUnavailable}
	}
	req.Header.Set("X-API-Key", c.apiKey)

	status, _, err := c.do(req)
	if err != nil {
		return err
	}
	switch status {
	case http.StatusOK, http.StatusNotFound:
		return nil
	case http.StatusUnauthorized:
		return &Error{Err: ErrUnauthorized, Status: status}
	default:
		return &Error{Err: ErrUnavailable, Status: status}
	}
}

// Health reports whether the service (and its model) is up. Unauthenticated.
func (c *Client) Health(ctx context.Context) (HealthResult, error) {
	var out HealthResult
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/health", nil)
	if err != nil {
		return out, &Error{Err: ErrUnavailable}
	}
	status, payload, err := c.do(req)
	if err != nil {
		return out, err
	}
	if status != http.StatusOK {
		return out, &Error{Err: ErrUnavailable, Status: status}
	}
	if err := json.Unmarshal(payload, &out); err != nil {
		return out, &Error{Err: ErrUnavailable, Status: status}
	}
	return out, nil
}

func (c *Client) do(req *http.Request) (int, []byte, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, &Error{Err: ErrUnavailable}
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, nil, &Error{Err: ErrUnavailable, Status: resp.StatusCode}
	}
	return resp.StatusCode, payload, nil
}

func detailOf(payload []byte) string {
	var e struct {
		Detail string `json:"detail"`
	}
	if err := json.Unmarshal(payload, &e); err != nil {
		return ""
	}
	return strings.TrimSpace(e.Detail)
}

// tooShortDetail recognises the service's "speak longer" wording. The service
// has no machine-readable code, so this phrases list is the discriminator:
// anything else on a 400 is invalid audio and must fail closed, never ride
// the short-command trust window.
func tooShortDetail(detail string) bool {
	d := strings.ToLower(detail)
	for _, phrase := range []string{"at least 2 seconds", "at least 2.0s", "2 seconds", "2.0s"} {
		if strings.Contains(d, phrase) {
			return true
		}
	}
	return false
}
