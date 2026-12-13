package voice

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

var (
	// ErrNoSession means the session has no state yet. A new session is a normal
	// start, not a failure: Begin treats it as zero state.
	ErrNoSession = errors.New("voice: session not found")
	// ErrStaleTurn means a newer turn claimed the session (barge-in) or a newer
	// turn already mutated the draft. The stale turn must not write.
	ErrStaleTurn = errors.New("voice: superseded by a newer turn")
	// ErrVersionConflict is returned by a store when the compare-and-set lost a
	// race. The caller retries or treats the turn as stale.
	ErrVersionConflict = errors.New("voice: draft version conflict")
	// ErrTurnClosed means the turn handle was already finished.
	ErrTurnClosed = errors.New("voice: turn already finished")
)

// Store persists session state. Implementations must provide real
// compare-and-set semantics on Version: two concurrent turns from the same
// socket must never both succeed.
type Store interface {
	Load(ctx context.Context, sessionID string) (State, error)
	// SaveCAS writes st only when the stored version equals expectVersion.
	// A missing key has version 0. Returns ErrVersionConflict otherwise.
	SaveCAS(ctx context.Context, sessionID string, st State, expectVersion int64) error
}

// Manager owns the turn sequence for every session. One Manager is shared by
// the whole API process; it is safe for concurrent use.
//
// Turn lifecycle: Begin → (Apply …) → Settle on success, or Rollback on
// failure. A turn that does neither is treated as interrupted, and the next
// Begin restores that turn's starting draft before reading anything.
type Manager struct {
	store Store
	now   func() time.Time
}

func NewManager(store Store) *Manager {
	return &Manager{store: store, now: func() time.Time { return time.Now().UTC() }}
}

// Turn is one in-flight conversational turn. Its context is what a barge-in
// cancels: cancelling it aborts the model call, the tool loop and the TTS
// stream together, so nothing from an abandoned turn can land later.
type Turn struct {
	sessionID string
	seq       int64
	ctx       context.Context
	cancel    context.CancelFunc
	snapshot  Base

	bizID  string
	userID string
	vocab  func(string)
	// detected is the language the recogniser heard for this turn's audio
	// ("hi-IN", "en-IN", …). Empty means unknown: the brain then uses its
	// defaults instead of pinning the reply language.
	detected string

	mu     sync.Mutex
	closed bool
}

// SetIdentity records who this turn belongs to. It is filled from the
// authenticated session, never from a model argument.
func (t *Turn) SetIdentity(businessID, userID string) {
	t.mu.Lock()
	t.bizID, t.userID = businessID, userID
	t.mu.Unlock()
}

func (t *Turn) BusinessID() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.bizID
}

// SetVocabHook registers the session's vocabulary callback. The gateway uses it
// to nudge the recogniser toward a name it has just learned.
func (t *Turn) SetVocabHook(fn func(string)) {
	t.mu.Lock()
	t.vocab = fn
	t.mu.Unlock()
}

// NotifyVocab tells the session about a newly learned name, if anyone is listening.
func (t *Turn) NotifyVocab(name string) {
	t.mu.Lock()
	fn := t.vocab
	t.mu.Unlock()
	if fn != nil && strings.TrimSpace(name) != "" {
		fn(name)
	}
}

func (t *Turn) UserID() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.userID
}

func (t *Turn) Seq() int64               { return t.seq }
func (t *Turn) SessionID() string        { return t.sessionID }
func (t *Turn) Context() context.Context { return t.ctx }
func (t *Turn) Canceled() bool           { return t.ctx.Err() != nil }

// SetDetectedLanguage records the language the recogniser heard for this
// turn. It is set by the gateway from the STT result, never from the client.
func (t *Turn) SetDetectedLanguage(language string) {
	t.mu.Lock()
	t.detected = language
	t.mu.Unlock()
}

func (t *Turn) DetectedLanguage() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.detected
}

// Finish releases the turn without settling it. Safe to call more than once.
// Use it on error paths; use Manager.Settle on success.
func (t *Turn) Finish() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	t.mu.Unlock()
	t.cancel()
}

// Cancel aborts the turn's context immediately. This is the barge-in path: the
// gateway cancels, then begins the next turn, which restores this turn's base.
func (t *Turn) Cancel() { t.cancel() }

// Begin claims the session for a new turn and records the draft it starts from.
//
// If the previous turn never settled, it was interrupted: its base is restored
// first. That is what stops abandoned partial work from leaking into this turn,
// and it is why a late rollback from the old turn can never undo this one.
func (m *Manager) Begin(ctx context.Context, sessionID string) (*Turn, State, error) {
	if sessionID == "" {
		return nil, State{}, fmt.Errorf("voice: empty session id")
	}

	cur, err := m.load(ctx, sessionID)
	if err != nil {
		return nil, State{}, err
	}

	// An unsettled base means the turn that wrote it never completed.
	if cur.Base != nil {
		cur.Draft = cloneDraft(cur.Base.Draft)
		cur.Pending = clonePending(cur.Base.Pending)
		cur.Recent = cloneRecent(cur.Base.Recent)
		cur.MutationSeq = 0
		cur.Base = nil
	}

	turnCtx, cancel := context.WithCancel(ctx)
	t := &Turn{
		sessionID: sessionID,
		seq:       cur.Seq + 1,
		ctx:       turnCtx,
		cancel:    cancel,
	}

	base := Base{
		Seq:     t.seq,
		Draft:   cloneDraft(cur.Draft),
		Pending: clonePending(cur.Pending),
		Recent:  cloneRecent(cur.Recent),
	}
	t.snapshot = base

	prevVersion := cur.Version
	cur.Seq = t.seq
	cur.Base = &Base{
		Seq:     base.Seq,
		Draft:   cloneDraft(base.Draft),
		Pending: clonePending(base.Pending),
		Recent:  cloneRecent(base.Recent),
	}
	cur.Version = prevVersion + 1
	cur.UpdatedAt = m.now()

	if err := m.store.SaveCAS(ctx, sessionID, cur, prevVersion); err != nil {
		cancel()
		return nil, State{}, err
	}
	return t, cur, nil
}

// Apply mutates the session state for this turn. It refuses to write when a
// newer turn has claimed the session, which is what stops two turns from
// interleaving on one draft.
func (m *Manager) Apply(t *Turn, mutate func(*State) error) error {
	return m.apply(t, mutate, true)
}

// ApplyKeepalive is Apply for turns that must still be allowed to write after
// their own cancellation (the commit path after a confirmed gate). It still
// honours staleness.
func (m *Manager) ApplyKeepalive(t *Turn, mutate func(*State) error) error {
	return m.apply(t, mutate, false)
}

func (m *Manager) apply(t *Turn, mutate func(*State) error, honourCancel bool) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return ErrTurnClosed
	}
	if honourCancel && t.ctx.Err() != nil {
		return ErrStaleTurn
	}

	// The write context survives this turn's cancellation: a rollback or a
	// commit must still reach the store after a barge-in.
	ctx := context.WithoutCancel(t.ctx)

	cur, err := m.load(ctx, t.sessionID)
	if err != nil {
		return err
	}
	if cur.Seq != t.seq {
		return ErrStaleTurn
	}

	prevVersion := cur.Version
	if mutate != nil {
		if err := mutate(&cur); err != nil {
			return err
		}
	}
	cur.Version = prevVersion + 1
	cur.Seq = t.seq
	cur.MutationSeq = t.seq
	cur.UpdatedAt = m.now()

	return m.store.SaveCAS(ctx, t.sessionID, cur, prevVersion)
}

// Settle marks this turn's draft as the new baseline. Call it once, on success.
// A turn that is never settled is treated as interrupted by the next Begin.
func (m *Manager) Settle(t *Turn) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	ctx := context.WithoutCancel(t.ctx)
	cur, err := m.load(ctx, t.sessionID)
	if err != nil {
		return err
	}
	if cur.Base == nil || cur.Base.Seq != t.seq {
		return ErrStaleTurn
	}

	prevVersion := cur.Version
	cur.Base = nil
	cur.Version = prevVersion + 1
	cur.UpdatedAt = m.now()
	return m.store.SaveCAS(ctx, t.sessionID, cur, prevVersion)
}

// Rollback restores the draft this turn started from and clears its claim.
//
// It is safe by construction:
//   - if this turn still owns its base, the base is restored;
//   - if a newer turn already started from that base, the undo already happened
//     and this call is a no-op;
//   - otherwise a newer turn has its own work in place and this turn must not
//     touch it.
func (m *Manager) Rollback(t *Turn) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	ctx := context.WithoutCancel(t.ctx)
	cur, err := m.load(ctx, t.sessionID)
	if err != nil {
		return err
	}

	switch {
	case cur.Base != nil && cur.Base.Seq == t.seq:
		prevVersion := cur.Version
		cur.Draft = cloneDraft(cur.Base.Draft)
		cur.Pending = clonePending(cur.Base.Pending)
		cur.Recent = cloneRecent(cur.Base.Recent)
		cur.Base = nil
		cur.MutationSeq = 0
		cur.Version = prevVersion + 1
		cur.UpdatedAt = m.now()
		return m.store.SaveCAS(ctx, t.sessionID, cur, prevVersion)

	case cur.Base == nil || cur.Base.Seq > t.seq:
		// A newer turn has already taken over. If it started from our base, our
		// undo is already applied; either way, its work is not ours to remove.
		if cur.MutationSeq == t.seq {
			return ErrStaleTurn
		}
		return nil

	default:
		return ErrStaleTurn
	}
}

// Resume loads the current state without claiming a turn. The audio gateway
// uses it to restore the pending gate and draft on socket reconnect.
func (m *Manager) Resume(ctx context.Context, sessionID string) (State, error) {
	st, err := m.store.Load(ctx, sessionID)
	if errors.Is(err, ErrNoSession) {
		return State{}, nil
	}
	return st, err
}

func (m *Manager) load(ctx context.Context, sessionID string) (State, error) {
	cur, err := m.store.Load(ctx, sessionID)
	if errors.Is(err, ErrNoSession) {
		return State{}, nil
	}
	if err != nil {
		return State{}, err
	}
	return cur, nil
}
