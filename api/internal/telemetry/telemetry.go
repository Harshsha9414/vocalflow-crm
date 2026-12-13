// Package telemetry carries zero-PII per-turn measurements across the layers of
// the voice pipeline. Only sizes, hashes, timings and coarse outcomes leave the
// process; transcripts, customer names and amounts never do.
package telemetry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"sync"
)

// Outcome is the coarse result of one conversational turn.
type Outcome string

const (
	Committed Outcome = "committed"
	Read      Outcome = "read"
	Clarify   Outcome = "clarify"
	BargeIn   Outcome = "barge_in"
	Error     Outcome = "error"
)

// Turn is the per-turn collector. It is attached to the turn context so the
// brain and the gateway can write and read it without a global.
type Turn struct {
	mu         sync.Mutex
	promptSize int
	prefixHash string
	outcome    Outcome
	route      string
	decisionMS int64
	toolsSent  int
}

type turnKey struct{}

// NewTurn attaches a collector to ctx.
func NewTurn(ctx context.Context) (context.Context, *Turn) {
	t := &Turn{}
	return context.WithValue(ctx, turnKey{}, t), t
}

// From returns the collector on ctx, or nil when telemetry is not attached.
func From(ctx context.Context) *Turn {
	t, _ := ctx.Value(turnKey{}).(*Turn)
	return t
}

// RecordPrompt stores the size of the latest prompt and the hash of its
// cacheable prefix (static system + tool schemas, before the per-turn draft and
// memory block).
func RecordPrompt(ctx context.Context, system string, messages, tools any) {
	t := From(ctx)
	if t == nil {
		return
	}
	msg, _ := json.Marshal(messages)
	toolsJSON, _ := json.Marshal(tools)
	prefix := system
	if i := strings.Index(system, "\n\nOpen draft: "); i >= 0 {
		prefix = system[:i]
	}
	sum := sha256.Sum256(append(append([]byte(prefix), 0), toolsJSON...))

	t.mu.Lock()
	t.promptSize = len(system) + len(msg)
	t.prefixHash = hex.EncodeToString(sum[:])
	t.mu.Unlock()
}

// SetOutcome records the coarse result. Later calls win, so a commit path can
// override the default "read".
func SetOutcome(ctx context.Context, o Outcome) {
	t := From(ctx)
	if t == nil {
		return
	}
	t.mu.Lock()
	t.outcome = o
	t.mu.Unlock()
}

// SetDecision records the batched Decisions routing latency.
func SetDecision(ctx context.Context, ms int64) {
	t := From(ctx)
	if t == nil {
		return
	}
	t.mu.Lock()
	t.decisionMS = ms
	t.mu.Unlock()
}

// SetRoute records which router path served the turn.
func SetRoute(ctx context.Context, route string) {
	t := From(ctx)
	if t == nil {
		return
	}
	t.mu.Lock()
	t.route = route
	t.mu.Unlock()
}

// SetToolsSent records how many tool schemas the model received.
func SetToolsSent(ctx context.Context, n int) {
	t := From(ctx)
	if t == nil {
		return
	}
	t.mu.Lock()
	t.toolsSent = n
	t.mu.Unlock()
}

// RouteSnapshot returns the control-plane values. A nil collector is zero.
func RouteSnapshot(ctx context.Context) (route string, decisionMS int64, toolsSent int) {
	t := From(ctx)
	if t == nil {
		return "", 0, 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.route, t.decisionMS, t.toolsSent
}

// Snapshot returns the collected values. A nil collector is the zero value.
func Snapshot(ctx context.Context) (promptBytes int, prefixHash string, outcome Outcome) {
	t := From(ctx)
	if t == nil {
		return 0, "", ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.promptSize, t.prefixHash, t.outcome
}
