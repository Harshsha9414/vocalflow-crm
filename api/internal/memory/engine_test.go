package memory

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fakeEmbedder maps words to fixed axes so similarity is predictable in tests.
// "credit/udhaar" share an axis; "discount" is orthogonal.
type fakeEmbedder struct {
	fail bool
}

func (f fakeEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	if f.fail {
		return nil, errors.New("embedding service down")
	}
	lower := strings.ToLower(text)
	v := make([]float32, 5)
	if strings.Contains(lower, "udhaar") || strings.Contains(lower, "credit") || strings.Contains(lower, "15 din") {
		v[0] = 1
	}
	if strings.Contains(lower, "discount") {
		v[1] = 1
	}
	if strings.Contains(lower, "biscuit") {
		v[2] = 1
	}
	if strings.Contains(lower, "gst") || strings.Contains(lower, "bill") {
		v[3] = 1
	}
	// A dedicated "none of the above" axis, so an unmatched fact is orthogonal to
	// every real topic rather than sharing a direction by accident.
	if v[0] == 0 && v[1] == 0 && v[2] == 0 && v[3] == 0 {
		v[4] = 1
	}
	return v, nil
}

func newEngine(fail bool) (*Engine, *MemStore) {
	store := NewMemStore()
	return NewEngine(store, fakeEmbedder{fail: fail}), store
}

func TestSaveThenRetrieve(t *testing.T) {
	e, _ := newEngine(false)
	ctx := context.Background()

	if _, err := e.Save(ctx, Memory{BusinessID: "biz-a", Fact: "Shyam ko 15 din ka udhaar dete hain", Category: "customer"}); err != nil {
		t.Fatal(err)
	}

	got := e.Retrieve(ctx, "biz-a", "Shyam ka udhaar kitna hai", 5)
	if len(got) != 1 || got[0].Fact == "" {
		t.Fatalf("fact not retrieved: %+v", got)
	}
	if got[0].Score < 0.9 {
		t.Fatalf("expected a strong match, got %f", got[0].Score)
	}
}

func TestUnrelatedFactIsNotInjected(t *testing.T) {
	e, _ := newEngine(false)
	ctx := context.Background()

	if _, err := e.Save(ctx, Memory{BusinessID: "biz-a", Fact: "Biscuits ka rate 30 rupaye hai"}); err != nil {
		t.Fatal(err)
	}
	if got := e.Retrieve(ctx, "biz-a", "Shyam ko udhaar", 5); len(got) != 0 {
		t.Fatalf("unrelated fact injected: %+v", got)
	}
}

func TestForgetInvalidatesImmediately(t *testing.T) {
	e, _ := newEngine(false)
	ctx := context.Background()

	saved, err := e.Save(ctx, Memory{BusinessID: "biz-a", Fact: "Shyam ko 15 din ka udhaar"})
	if err != nil {
		t.Fatal(err)
	}
	// Warm the cache.
	if got := e.Retrieve(ctx, "biz-a", "Shyam udhaar", 5); len(got) != 1 {
		t.Fatalf("expected the fact before forgetting: %+v", got)
	}
	if err := e.Forget(ctx, "biz-a", saved.ID); err != nil {
		t.Fatal(err)
	}
	if got := e.Retrieve(ctx, "biz-a", "Shyam udhaar", 5); len(got) != 0 {
		t.Fatalf("forgotten fact still retrieved: %+v", got)
	}
}

// Memory is an enhancement: an embedding outage must not fail the turn.
func TestRetrievalDegradesToNothing(t *testing.T) {
	e, _ := newEngine(true)
	ctx := context.Background()

	if got := e.Retrieve(ctx, "biz-a", "anything", 5); got != nil {
		t.Fatalf("expected nil on embedder failure, got %+v", got)
	}
}

// Saving during an outage must fail loudly, never store a zero vector.
func TestSaveFailsLoudlyWithoutEmbedding(t *testing.T) {
	e, store := newEngine(true)
	ctx := context.Background()

	if _, err := e.Save(ctx, Memory{BusinessID: "biz-a", Fact: "poison"}); !errors.Is(err, ErrNoEmbedding) {
		t.Fatalf("err = %v, want ErrNoEmbedding", err)
	}
	if list, _ := store.List(ctx, "biz-a"); len(list) != 0 {
		t.Fatalf("a fact was stored without an embedding: %+v", list)
	}
}

func TestBusinessesAreIsolated(t *testing.T) {
	e, _ := newEngine(false)
	ctx := context.Background()

	if _, err := e.Save(ctx, Memory{BusinessID: "biz-b", Fact: "B-Customer ko udhaar"}); err != nil {
		t.Fatal(err)
	}
	if got := e.Retrieve(ctx, "biz-a", "udhaar", 5); len(got) != 0 {
		t.Fatalf("business A saw business B's memory: %+v", got)
	}
}

func TestRetrieveRespectsLimitAndOrder(t *testing.T) {
	e, _ := newEngine(false)
	ctx := context.Background()

	for i := 0; i < 7; i++ {
		if _, err := e.Save(ctx, Memory{BusinessID: "biz-a", Fact: "udhaar note " + string(rune('a'+i))}); err != nil {
			t.Fatal(err)
		}
	}
	got := e.Retrieve(ctx, "biz-a", "udhaar", 5)
	if len(got) != 5 {
		t.Fatalf("limit not applied: %d", len(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i].Score > got[i-1].Score {
			t.Fatalf("results not ordered by score: %+v", got)
		}
	}
}

func TestCosineBasics(t *testing.T) {
	if Cosine([]float32{1, 0}, []float32{1, 0}) < 0.999 {
		t.Fatal("identical vectors should score 1")
	}
	if Cosine([]float32{1, 0}, []float32{0, 1}) != 0 {
		t.Fatal("orthogonal vectors should score 0")
	}
	if Cosine([]float32{1}, []float32{1, 2}) != 0 {
		t.Fatal("mismatched lengths should score 0")
	}
}
