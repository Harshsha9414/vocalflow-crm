package voice

import (
	"context"
	"encoding/json"
	"sync"
)

// MemStore is the in-process Store. It exists for tests and for the Phase 0
// harness; production uses RedisStore so a socket reconnect or a second API
// instance sees the same draft.
type MemStore struct {
	mu   sync.Mutex
	data map[string]State
}

func NewMemStore() *MemStore {
	return &MemStore{data: make(map[string]State)}
}

func (m *MemStore) Load(_ context.Context, sessionID string) (State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.data[sessionID]
	if !ok {
		return State{}, ErrNoSession
	}
	return deepCopyState(st), nil
}

func (m *MemStore) SaveCAS(_ context.Context, sessionID string, st State, expectVersion int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	cur, ok := m.data[sessionID]
	curVersion := int64(0)
	if ok {
		curVersion = cur.Version
	}
	if curVersion != expectVersion {
		return ErrVersionConflict
	}
	m.data[sessionID] = deepCopyState(st)
	return nil
}

// Peek returns a copy of the stored state without the ErrNoSession dance. Tests
// and the harness inspect the draft through it.
func (m *MemStore) Peek(sessionID string) (State, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.data[sessionID]
	return deepCopyState(st), ok
}

// deepCopyState keeps callers from aliasing the slices stored here. A shallow
// copy would let a caller mutate Recent or Draft.Lines behind the store's back,
// which would make the CAS meaningless.
func deepCopyState(st State) State {
	raw, err := json.Marshal(st)
	if err != nil {
		return st
	}
	var out State
	if err := json.Unmarshal(raw, &out); err != nil {
		return st
	}
	return out
}
