// Package memory implements the semantic tier: user-fed facts, ranked by cosine
// similarity against the owner's current words.
//
// The engine is deliberately interface-first. Storage and embeddings are both
// injected, so the ranking and cache rules can be tested offline with a fake
// embedder, and a Mongo or Gemini outage degrades to "no memories" rather than a
// failed voice turn.
package memory

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

// Memory is one permanent, user-fed fact.
type Memory struct {
	ID         string
	BusinessID string
	Fact       string
	Category   string
	EntityRef  string
	Embedding  []float32
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// Store persists memories. Implementations must scope every read and write by
// business id.
type Store interface {
	Save(ctx context.Context, m Memory) error
	Delete(ctx context.Context, businessID, memoryID string) error
	List(ctx context.Context, businessID string) ([]Memory, error)
}

// Embedder turns text into a vector. If it fails during retrieval the engine
// returns no facts; if it fails during save, the save fails loudly rather than
// storing a zero vector that would match everything.
type Embedder interface {
	Embed(ctx context.Context, text string) ([]float32, error)
}

// ErrNoEmbedding is returned when a fact cannot be embedded. Storing a
// zero-vector is worse than refusing: it would rank against every query.
var ErrNoEmbedding = errors.New("memory: could not embed the fact")

// Engine is one process-wide memory service.
type Engine struct {
	store Store
	embed Embedder

	mu    sync.RWMutex
	cache map[string][]Memory // business id → memories
}

func NewEngine(store Store, embed Embedder) *Engine {
	return &Engine{store: store, embed: embed, cache: make(map[string][]Memory)}
}

// Save embeds and stores a fact, then invalidates the business's cache.
func (e *Engine) Save(ctx context.Context, m Memory) (Memory, error) {
	if strings.TrimSpace(m.Fact) == "" {
		return Memory{}, fmt.Errorf("memory: empty fact")
	}
	if e.embed == nil {
		return Memory{}, ErrNoEmbedding
	}
	vec, err := e.embed.Embed(ctx, m.Fact)
	if err != nil {
		return Memory{}, fmt.Errorf("%w: %v", ErrNoEmbedding, err)
	}
	if len(vec) == 0 {
		return Memory{}, ErrNoEmbedding
	}

	now := time.Now().UTC()
	m.Embedding = vec
	if m.ID == "" {
		m.ID = fmt.Sprintf("mem-%d", now.UnixNano())
	}
	if m.CreatedAt.IsZero() {
		m.CreatedAt = now
	}
	m.UpdatedAt = now

	if err := e.store.Save(ctx, m); err != nil {
		return Memory{}, err
	}
	e.invalidate(m.BusinessID)
	return m, nil
}

// Forget deletes a fact and invalidates the cache immediately, so the next
// retrieval cannot resurrect it.
func (e *Engine) Forget(ctx context.Context, businessID, memoryID string) error {
	if err := e.store.Delete(ctx, businessID, memoryID); err != nil {
		return err
	}
	e.invalidate(businessID)
	return nil
}

// Retrieve ranks a business's memories against the query and returns the best
// few. Any embedding or storage failure yields nil: memory is an enhancement, and
// losing it must never fail the turn.
func (e *Engine) Retrieve(ctx context.Context, businessID, query string, limit int) []Fact {
	if strings.TrimSpace(query) == "" || e.embed == nil {
		return nil
	}
	vec, err := e.embed.Embed(ctx, query)
	if err != nil || len(vec) == 0 {
		return nil
	}

	all, err := e.load(ctx, businessID)
	if err != nil {
		return nil
	}

	scored := make([]Fact, 0, len(all))
	for _, m := range all {
		if len(m.Embedding) != len(vec) {
			// A vector from a different model cannot be compared; skip it rather
			// than scoring noise.
			continue
		}
		score := Cosine(vec, m.Embedding)
		scored = append(scored, Fact{
			ID: m.ID, Fact: m.Fact, Category: m.Category, Score: score,
		})
	}
	sort.Slice(scored, func(i, j int) bool { return scored[i].Score > scored[j].Score })

	out := make([]Fact, 0, limit)
	for _, f := range scored {
		if len(out) >= limit {
			break
		}
		if f.Score < MinScore {
			break
		}
		out = append(out, f)
	}
	return out
}

// List returns a business's stored facts in insertion order, without scoring.
func (e *Engine) List(ctx context.Context, businessID string) ([]Memory, error) {
	return e.load(ctx, businessID)
}

func (e *Engine) load(ctx context.Context, businessID string) ([]Memory, error) {
	e.mu.RLock()
	cached, ok := e.cache[businessID]
	e.mu.RUnlock()
	if ok {
		return cached, nil
	}

	all, err := e.store.List(ctx, businessID)
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	e.cache[businessID] = all
	e.mu.Unlock()
	return all, nil
}

func (e *Engine) invalidate(businessID string) {
	e.mu.Lock()
	delete(e.cache, businessID)
	e.mu.Unlock()
}

// Cosine is the similarity used everywhere in this package.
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

// MemStore is an in-process Store for tests and for the offline CI scenarios.
type MemStore struct {
	mu      sync.Mutex
	byBiz   map[string][]Memory
	deleted int
}

func NewMemStore() *MemStore {
	return &MemStore{byBiz: make(map[string][]Memory)}
}

func (s *MemStore) Save(_ context.Context, m Memory) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.byBiz[m.BusinessID]
	for i := range list {
		if list[i].ID == m.ID {
			list[i] = m
			s.byBiz[m.BusinessID] = list
			return nil
		}
	}
	s.byBiz[m.BusinessID] = append(list, m)
	return nil
}

func (s *MemStore) Delete(_ context.Context, businessID, memoryID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.byBiz[businessID]
	out := list[:0]
	for _, m := range list {
		if m.ID != memoryID {
			out = append(out, m)
			continue
		}
		s.deleted++
	}
	s.byBiz[businessID] = out
	return nil
}

func (s *MemStore) List(_ context.Context, businessID string) ([]Memory, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Memory(nil), s.byBiz[businessID]...), nil
}
