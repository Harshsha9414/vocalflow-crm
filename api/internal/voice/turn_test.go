package voice

import (
	"context"
	"errors"
	"testing"
	"time"
)

func newTestSession(t *testing.T) (*Manager, *MemStore) {
	t.Helper()
	store := NewMemStore()
	return NewManager(store), store
}

func addLine(name string) func(*State) error {
	return func(st *State) error {
		st.Draft.Kind = "bill"
		st.Draft.CustomerName = "Shyam"
		st.Draft.Lines = append(st.Draft.Lines, DraftLine{
			ItemName: name, Qty: "20", Unit: "packet",
			AmountMode: "rate", RatePaise: 3000,
		})
		return nil
	}
}

func TestBeginClaimsSequenceAndPersists(t *testing.T) {
	m, store := newTestSession(t)
	ctx := context.Background()

	turn, st, err := m.Begin(ctx, "ses-1")
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if turn.Seq() != 1 {
		t.Fatalf("seq = %d, want 1", turn.Seq())
	}
	if st.Seq != 1 {
		t.Fatalf("state seq = %d, want 1", st.Seq)
	}

	persisted, ok := store.Peek("ses-1")
	if !ok {
		t.Fatal("state was not persisted")
	}
	if persisted.Seq != 1 {
		t.Fatalf("persisted seq = %d, want 1", persisted.Seq)
	}
	if persisted.MutationSeq != 0 {
		t.Fatalf("begin must not record a mutation, got %d", persisted.MutationSeq)
	}
	if persisted.Base == nil || persisted.Base.Seq != 1 {
		t.Fatalf("begin must record the turn's base, got %+v", persisted.Base)
	}
}

func TestApplyPersistsDraft(t *testing.T) {
	m, store := newTestSession(t)
	ctx := context.Background()

	turn, _, err := m.Begin(ctx, "ses-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Apply(turn, addLine("biscuits")); err != nil {
		t.Fatalf("apply: %v", err)
	}

	st, _ := store.Peek("ses-1")
	if len(st.Draft.Lines) != 1 || st.Draft.Lines[0].ItemName != "biscuits" {
		t.Fatalf("draft not persisted: %+v", st.Draft)
	}
	if st.MutationSeq != 1 {
		t.Fatalf("mutation seq = %d, want 1", st.MutationSeq)
	}
	if st.Version != 2 { // begin wrote v1, apply wrote v2
		t.Fatalf("version = %d, want 2", st.Version)
	}
}

func TestRollbackRestoresSnapshot(t *testing.T) {
	m, store := newTestSession(t)
	ctx := context.Background()

	turn, _, err := m.Begin(ctx, "ses-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Apply(turn, addLine("biscuits")); err != nil {
		t.Fatal(err)
	}
	if err := m.Rollback(turn); err != nil {
		t.Fatalf("rollback: %v", err)
	}

	st, _ := store.Peek("ses-1")
	if len(st.Draft.Lines) != 0 {
		t.Fatalf("rollback left lines behind: %+v", st.Draft.Lines)
	}
	if st.Draft.CustomerName != "" {
		t.Fatalf("rollback left the customer behind: %q", st.Draft.CustomerName)
	}
	if st.Base != nil {
		t.Fatalf("rollback must clear the base: %+v", st.Base)
	}
}

// A successful turn settles, which is what makes its draft survive the next one.
func TestSettleKeepsDraftAcrossTurns(t *testing.T) {
	m, store := newTestSession(t)
	ctx := context.Background()

	t1, _, err := m.Begin(ctx, "ses-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Apply(t1, addLine("biscuits")); err != nil {
		t.Fatal(err)
	}
	if err := m.Settle(t1); err != nil {
		t.Fatalf("settle: %v", err)
	}

	_, st2, err := m.Begin(ctx, "ses-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(st2.Draft.Lines) != 1 {
		t.Fatalf("settled draft must persist, got %d lines", len(st2.Draft.Lines))
	}
	st, _ := store.Peek("ses-1")
	if len(st.Draft.Lines) != 1 {
		t.Fatalf("settled draft lost: %+v", st.Draft)
	}
}

// An unsettled turn was interrupted: the next Begin restores its base, so the
// new turn never starts on top of abandoned work.
func TestBeginRestoresInterruptedBase(t *testing.T) {
	m, store := newTestSession(t)
	ctx := context.Background()

	t1, _, err := m.Begin(ctx, "ses-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Apply(t1, addLine("biscuits")); err != nil {
		t.Fatal(err)
	}
	t1.Cancel()

	_, st2, err := m.Begin(ctx, "ses-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(st2.Draft.Lines) != 0 {
		t.Fatalf("turn 2 inherited abandoned work: %+v", st2.Draft.Lines)
	}
	st, _ := store.Peek("ses-1")
	if len(st.Draft.Lines) != 0 {
		t.Fatalf("store still holds abandoned work: %+v", st.Draft.Lines)
	}
	if st.MutationSeq != 0 {
		t.Fatalf("mutation seq = %d, want 0 after adopting a base", st.MutationSeq)
	}
}

// The exact barge-in interleaving: turn 1 mutates, is cancelled, turn 2 begins
// and mutates, and turn 1's late rollback must not touch turn 2's work.
func TestBargeInInterleavingNeverLosesNewerWork(t *testing.T) {
	m, store := newTestSession(t)
	ctx := context.Background()

	// Turn 1: the owner starts a bill, the model adds one line.
	t1, _, err := m.Begin(ctx, "ses-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Apply(t1, addLine("biscuits")); err != nil {
		t.Fatal(err)
	}

	// Barge-in: the gateway cancels turn 1 and immediately claims turn 2.
	t1.Cancel()
	t2, st2, err := m.Begin(ctx, "ses-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(st2.Draft.Lines) != 0 {
		t.Fatalf("turn 2 began on turn 1's partial work: %+v", st2.Draft.Lines)
	}

	// Turn 1's model call finishes after the interruption and tries to write.
	if err := m.Apply(t1, addLine("chawal")); !errors.Is(err, ErrStaleTurn) {
		t.Fatalf("stale apply err = %v, want ErrStaleTurn", err)
	}

	// Turn 2 produces the real result.
	if err := m.Apply(t2, addLine("chawal")); err != nil {
		t.Fatalf("turn 2 apply: %v", err)
	}

	// Turn 1's cleanup arrives last. It must be a no-op, not an overwrite.
	if err := m.Rollback(t1); err != nil {
		t.Fatalf("late rollback should be a no-op, got %v", err)
	}

	st, _ := store.Peek("ses-1")
	if len(st.Draft.Lines) != 1 {
		t.Fatalf("expected exactly one line, got %+v", st.Draft.Lines)
	}
	if st.Draft.Lines[0].ItemName != "chawal" {
		t.Fatalf("turn 2's line was replaced: %+v", st.Draft.Lines)
	}
	if st.MutationSeq != t2.Seq() {
		t.Fatalf("mutation seq = %d, want %d", st.MutationSeq, t2.Seq())
	}
	if st.Seq != t2.Seq() {
		t.Fatalf("owner = %d, want %d", st.Seq, t2.Seq())
	}
}

// If turn 2 has already written, turn 1's rollback must be refused outright
// when it has no claim left at all (settled and superseded).
func TestLateRollbackAfterSettleIsRefused(t *testing.T) {
	m, store := newTestSession(t)
	ctx := context.Background()

	t1, _, err := m.Begin(ctx, "ses-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Apply(t1, addLine("biscuits")); err != nil {
		t.Fatal(err)
	}
	if err := m.Settle(t1); err != nil {
		t.Fatal(err)
	}

	if _, _, err := m.Begin(ctx, "ses-1"); err != nil {
		t.Fatal(err)
	}
	if err := m.Rollback(t1); !errors.Is(err, ErrStaleTurn) {
		t.Fatalf("err = %v, want ErrStaleTurn", err)
	}

	st, _ := store.Peek("ses-1")
	if len(st.Draft.Lines) != 1 {
		t.Fatalf("settled work was erased: %+v", st.Draft.Lines)
	}
}

func TestSettleRefusedAfterNewerTurnClaims(t *testing.T) {
	m, _ := newTestSession(t)
	ctx := context.Background()

	t1, _, err := m.Begin(ctx, "ses-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Apply(t1, addLine("biscuits")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Begin(ctx, "ses-1"); err != nil {
		t.Fatal(err)
	}
	if err := m.Settle(t1); !errors.Is(err, ErrStaleTurn) {
		t.Fatalf("err = %v, want ErrStaleTurn", err)
	}
}

func TestCancelledTurnCannotWrite(t *testing.T) {
	m, _ := newTestSession(t)
	ctx := context.Background()

	turn, _, err := m.Begin(ctx, "ses-1")
	if err != nil {
		t.Fatal(err)
	}
	turn.Cancel()
	if err := m.Apply(turn, addLine("biscuits")); !errors.Is(err, ErrStaleTurn) {
		t.Fatalf("cancelled apply err = %v, want ErrStaleTurn", err)
	}
}

func TestFinishIsIdempotent(t *testing.T) {
	m, _ := newTestSession(t)
	turn, _, err := m.Begin(context.Background(), "ses-1")
	if err != nil {
		t.Fatal(err)
	}
	turn.Finish()
	turn.Finish()
	if !turn.Canceled() {
		t.Fatal("turn should be cancelled")
	}
	if err := m.Apply(turn, addLine("x")); !errors.Is(err, ErrTurnClosed) {
		t.Fatalf("apply after finish err = %v, want ErrTurnClosed", err)
	}
}

func TestPendingGateLifecycle(t *testing.T) {
	m, store := newTestSession(t)
	ctx := context.Background()

	turn, _, err := m.Begin(ctx, "ses-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Apply(turn, func(st *State) error {
		st.Draft.Kind = "bill"
		st.Pending = &Pending{
			Kind:       "bill.commit",
			ProposalID: "prop-1",
			Prompt:     "Shyam ka ₹600 ka bill confirm karein?",
			OpenedSeq:  turn.Seq(),
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := m.Settle(turn); err != nil {
		t.Fatal(err)
	}

	st, _ := store.Peek("ses-1")
	if st.Pending == nil || st.Pending.ProposalID != "prop-1" {
		t.Fatalf("pending not stored: %+v", st.Pending)
	}

	turn2, _, err := m.Begin(ctx, "ses-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Apply(turn2, func(st *State) error {
		st.Pending = nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := m.Settle(turn2); err != nil {
		t.Fatal(err)
	}

	st, _ = store.Peek("ses-1")
	if st.Pending != nil {
		t.Fatalf("pending not cleared: %+v", st.Pending)
	}
}

func TestConcurrentSessionsDoNotInterfere(t *testing.T) {
	m, _ := newTestSession(t)
	ctx := context.Background()

	a, _, err := m.Begin(ctx, "ses-a")
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := m.Begin(ctx, "ses-b")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Apply(a, addLine("biscuits")); err != nil {
		t.Fatal(err)
	}
	if err := m.Apply(b, addLine("chawal")); err != nil {
		t.Fatal(err)
	}
	if a.Seq() != 1 || b.Seq() != 1 {
		t.Fatalf("sequences should be independent: a=%d b=%d", a.Seq(), b.Seq())
	}
}

func TestEchoGateDropsDuringPlaybackAndTail(t *testing.T) {
	g := EchoGate{Tail: 250 * time.Millisecond}
	base := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	until := base.Add(2 * time.Second)

	if g.ShouldDrop(base.Add(-time.Second), time.Time{}) {
		t.Fatal("must not drop when nothing is playing")
	}
	if g.ShouldDrop(base, time.Time{}) {
		t.Fatal("must not drop when nothing is playing")
	}
	if !g.ShouldDrop(base.Add(time.Second), until) {
		t.Fatal("must drop while audio is playing")
	}
	if !g.ShouldDrop(until.Add(200*time.Millisecond), until) {
		t.Fatal("must drop during the ring-out tail")
	}
	if g.ShouldDrop(until.Add(300*time.Millisecond), until) {
		t.Fatal("must accept audio once the tail has passed")
	}
}

func TestSpeakerTracksPlayback(t *testing.T) {
	base := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	s := NewSpeaker(250 * time.Millisecond)
	s.now = func() time.Time { return base }

	s.Queue(base.Add(2 * time.Second))
	if !s.Speaking() {
		t.Fatal("should report speaking")
	}
	if !s.DropMic() {
		t.Fatal("should drop mic while speaking")
	}

	s.now = func() time.Time { return base.Add(2100 * time.Millisecond) }
	if s.Speaking() {
		t.Fatal("should not report speaking after the deadline")
	}
	if !s.DropMic() {
		t.Fatal("should still drop during the tail")
	}

	s.now = func() time.Time { return base.Add(2*time.Second + 300*time.Millisecond) }
	if s.DropMic() {
		t.Fatal("should accept mic after the tail")
	}
}

func TestSpeakerStoppedStartsTail(t *testing.T) {
	base := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	s := NewSpeaker(250 * time.Millisecond)
	s.now = func() time.Time { return base }
	s.Queue(base.Add(5 * time.Second))

	s.now = func() time.Time { return base.Add(500 * time.Millisecond) }
	s.Stopped()
	if s.Speaking() {
		t.Fatal("playback should be finished")
	}
	if !s.DropMic() {
		t.Fatal("tail must still mute the mic")
	}
}

func TestAppendRecentIsBoundedAndTrimmed(t *testing.T) {
	var st State
	for i := 0; i < 6; i++ {
		AppendRecent(&st, TurnRecord{Role: "user", Text: "one two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen sixteen seventeen eighteen nineteen twenty"}, 3)
	}
	if len(st.Recent) != 3 {
		t.Fatalf("recent = %d, want 3", len(st.Recent))
	}
	if len(st.Recent[2].Text) > 140 {
		t.Fatalf("recent text not trimmed: %q", st.Recent[2].Text)
	}
}

func TestDraftSummary(t *testing.T) {
	var d Draft
	if d.Summary() != "no draft" {
		t.Fatalf("empty summary = %q", d.Summary())
	}
	d = Draft{
		Kind:         "bill",
		CustomerName: "Shyam",
		Lines: []DraftLine{
			{ItemName: "biscuits", Qty: "20", Unit: "packet", AmountMode: "rate", RatePaise: 3000},
		},
	}
	got := d.Summary()
	if got != "bill · customer Shyam · 1 line(s)" {
		t.Fatalf("summary = %q", got)
	}
	if lines := d.LinesSummary(); lines != "20 packet biscuits @ ₹30.00" {
		t.Fatalf("lines = %q", lines)
	}
}

func TestRupeesFormatting(t *testing.T) {
	cases := map[int64]string{0: "0.00", 5: "0.05", 60000: "600.00", 123456: "1234.56", -2500: "-25.00"}
	for paise, want := range cases {
		if got := rupees(paise); got != want {
			t.Fatalf("rupees(%d) = %q, want %q", paise, got, want)
		}
	}
}
