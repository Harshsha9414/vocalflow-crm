package ai

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"time"
)

// DefaultEmbeddingModel is used for Tier 2 semantic memory.
const DefaultEmbeddingModel = "gemini-embedding-001"

// Embeddings is the client used by the memory engine. Vectors are kept as
// float32 and compared in Go: a shop's memory is a few hundred short facts, so a
// linear cosine scan is microseconds and needs no vector database. That is the
// difference between a feature that ships and a Postgres/Atlas migration.
type Embeddings struct {
	apiKey string
	url    string
	model  string
	client *http.Client
}

func NewEmbeddings(apiKey, url, model string) *Embeddings {
	if strings.TrimSpace(model) == "" {
		model = DefaultEmbeddingModel
	}
	if strings.TrimSpace(url) == "" {
		url = "https://generativelanguage.googleapis.com/v1beta/models/" + model + ":embedContent"
	}
	return &Embeddings{
		apiKey: apiKey,
		url:    url,
		model:  model,
		client: &http.Client{Timeout: 8 * time.Second},
	}
}

// NewEmbeddingsFromEnv reads EMBEDDING_API_KEY only. It never reads
// DECISION_API_KEY (the confirmation key must not be reusable elsewhere) and it
// has no fallback to a general Google key: an empty value means semantic memory
// is off.
func NewEmbeddingsFromEnv() *Embeddings {
	return NewEmbeddings(os.Getenv("EMBEDDING_API_KEY"), os.Getenv("EMBEDDING_API_URL"), os.Getenv("EMBEDDING_MODEL"))
}

func (e *Embeddings) Available() bool {
	return e != nil && strings.TrimSpace(e.apiKey) != ""
}

func (e *Embeddings) Model() string { return e.model }

type embedRequest struct {
	Model   string       `json:"model"`
	Content embedContent `json:"content"`
}

type embedContent struct {
	Parts []embedPart `json:"parts"`
}

type embedPart struct {
	Text string `json:"text"`
}

func (e *Embeddings) Embed(ctx context.Context, text string) ([]float32, error) {
	if !e.Available() {
		return nil, fmt.Errorf("ai: embeddings key not set")
	}
	body, err := json.Marshal(embedRequest{
		Model:   "models/" + e.model,
		Content: embedContent{Parts: []embedPart{{Text: text}}},
	})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", e.apiKey)

	res, err := e.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ai: embeddings request: %w", err)
	}
	defer res.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, fmt.Errorf("ai: embeddings status %d: %s", res.StatusCode, truncate(string(raw), 300))
	}
	return decodeEmbedding(raw)
}

// decodeEmbedding accepts both documented response shapes: one object with
// "embedding": {"values": [...]} and a list under "embeddings".
func decodeEmbedding(raw []byte) ([]float32, error) {
	var doc struct {
		Embedding struct {
			Values []float64 `json:"values"`
		} `json:"embedding"`
		Embeddings []struct {
			Values []float64 `json:"values"`
		} `json:"embeddings"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("ai: decode embedding: %w", err)
	}
	values := doc.Embedding.Values
	if len(values) == 0 && len(doc.Embeddings) > 0 {
		values = doc.Embeddings[0].Values
	}
	if len(values) == 0 {
		return nil, fmt.Errorf("ai: embedding response had no values")
	}
	out := make([]float32, len(values))
	for i, v := range values {
		out[i] = float32(v)
	}
	return out, nil
}

// Cosine returns the cosine similarity of two vectors, in [-1, 1]. Identical
// direction is 1. Used for Tier 2 memory retrieval.
func Cosine(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		x, y := float64(a[i]), float64(b[i])
		dot += x * y
		na += x * x
		nb += y * y
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// EncodeVector packs a vector for storage in Mongo. Stored as little-endian
// float32 bytes rather than JSON: a 768-dimension memory fact costs 3KB of
// JSON text or 3KB of binary, but the binary avoids float formatting drift and
// parses without an allocation storm on every turn.
func EncodeVector(v []float32) []byte {
	out := make([]byte, 4*len(v))
	for i, f := range v {
		binary.LittleEndian.PutUint32(out[i*4:], math.Float32bits(f))
	}
	return out
}

func DecodeVector(b []byte) ([]float32, error) {
	if len(b)%4 != 0 {
		return nil, fmt.Errorf("ai: vector length %d is not a multiple of 4", len(b))
	}
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return out, nil
}
