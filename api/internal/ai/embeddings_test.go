package ai

import (
	"math"
	"testing"
)

func TestEmbeddingsDoesNotUseDecisionKey(t *testing.T) {
	t.Setenv("DECISION_API_KEY", "decision-key")
	t.Setenv("EMBEDDING_API_KEY", "")
	t.Setenv("GOOGLE_API_KEY", "")
	if NewEmbeddingsFromEnv().Available() {
		t.Fatal("embeddings must never read DECISION_API_KEY")
	}
}

func TestEmbeddingsReadsOnlyItsOwnKey(t *testing.T) {
	t.Setenv("EMBEDDING_API_KEY", "embed-key")
	t.Setenv("GOOGLE_API_KEY", "general-key")
	if got := NewEmbeddingsFromEnv().apiKey; got != "embed-key" {
		t.Fatalf("api key = %q, want embed-key", got)
	}
}

func TestCosine(t *testing.T) {
	a := []float32{1, 0, 0}
	if got := Cosine(a, a); math.Abs(got-1) > 1e-9 {
		t.Fatalf("identical cosine = %v, want 1", got)
	}
	if got := Cosine(a, []float32{0, 1, 0}); math.Abs(got) > 1e-9 {
		t.Fatalf("orthogonal cosine = %v, want 0", got)
	}
	if got := Cosine(a, []float32{1, 0}); got != 0 {
		t.Fatalf("mismatched length = %v, want 0", got)
	}
	if got := Cosine(nil, a); got != 0 {
		t.Fatalf("empty vector = %v, want 0", got)
	}
}

func TestVectorRoundTrip(t *testing.T) {
	in := []float32{0.25, -1.5, 3.75, 0}
	out, err := DecodeVector(EncodeVector(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != len(in) {
		t.Fatalf("len = %d, want %d", len(out), len(in))
	}
	for i := range in {
		if out[i] != in[i] {
			t.Fatalf("index %d = %v, want %v", i, out[i], in[i])
		}
	}
	if _, err := DecodeVector([]byte{1, 2, 3}); err == nil {
		t.Fatal("expected error for a length that is not a multiple of 4")
	}
}
