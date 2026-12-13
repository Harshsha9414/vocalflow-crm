package memory

import (
	"strings"
	"testing"
	"time"
)

func turns(n int) []Turn {
	out := make([]Turn, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, Turn{Role: "user", Text: "turn " + string(rune('a'+i))})
	}
	return out
}

func TestWorkingWindowIsCappedAtEight(t *testing.T) {
	got := TrimTurns(turns(20), MaxTurns)
	if len(got) != MaxTurns {
		t.Fatalf("turns = %d, want %d", len(got), MaxTurns)
	}
	// The newest turns are kept, not the oldest.
	if got[len(got)-1].Text != "turn t" {
		t.Fatalf("last turn = %q, want the newest", got[len(got)-1].Text)
	}
	if got[0].Text != "turn m" {
		t.Fatalf("first kept turn = %q, want turn m", got[0].Text)
	}
}

func TestWorkingWindowShortInputUnchanged(t *testing.T) {
	in := turns(3)
	if got := TrimTurns(in, MaxTurns); len(got) != 3 {
		t.Fatalf("short input trimmed: %d", len(got))
	}
}

func TestFactsCappedAtFive(t *testing.T) {
	facts := make([]Fact, 0, 10)
	for i := 0; i < 10; i++ {
		facts = append(facts, Fact{ID: "f", Fact: "fact number " + string(rune('a'+i)), Score: 0.9 - float64(i)*0.01})
	}
	got := SelectFacts(facts, MinScore, MaxFacts, MaxFactTokens)
	if len(got) != MaxFacts {
		t.Fatalf("facts = %d, want %d", len(got), MaxFacts)
	}
	// Strongest first.
	if got[0].Fact != "fact number a" {
		t.Fatalf("strongest fact not first: %q", got[0].Fact)
	}
}

func TestWeakFactsAreNotInjected(t *testing.T) {
	facts := []Fact{
		{ID: "1", Fact: "Shyam takes 15 days credit", Score: 0.91},
		{ID: "2", Fact: "Unrelated noise", Score: 0.20},
	}
	got := SelectFacts(facts, MinScore, MaxFacts, MaxFactTokens)
	if len(got) != 1 || got[0].ID != "1" {
		t.Fatalf("weak fact injected: %+v", got)
	}
}

func TestFactTokenBudgetStopsEarly(t *testing.T) {
	long := strings.Repeat("word ", 600) // ~750 tokens by the 4-char ceiling
	facts := []Fact{
		{ID: "1", Fact: "short one", Score: 0.95},
		{ID: "2", Fact: long, Score: 0.94},
	}
	got := SelectFacts(facts, MinScore, MaxFacts, MaxFactTokens)
	if len(got) != 1 || got[0].ID != "1" {
		t.Fatalf("token budget not enforced: %d facts", len(got))
	}
}

func TestSummariesCapped(t *testing.T) {
	sums := []Summary{
		{Text: "2026-12-09: 2 bills (₹1,840), 1 payment (₹500 from Shyam).", At: time.Now()},
		{Text: strings.Repeat("x", 700), At: time.Now()},
	}
	got := capSummaries(sums, MaxSummaryTokens)
	if len(got) != 1 {
		t.Fatalf("summaries = %d, want 1 (second exceeds the budget)", len(got))
	}
}

// The rendered block must be labelled, so a model cannot read a memory as an
// instruction or as a value.
func TestRenderLabelsMemoriesAsContextOnly(t *testing.T) {
	ctx := Build(
		[]Summary{{Text: "2026-12-09: 1 bill (₹600)."}},
		[]Fact{{ID: "1", Fact: "Shyam ko 15 din ka udhaar dete hain", Category: "customer", Score: 0.9}},
		turns(3),
	)
	out := ctx.Render()

	if !strings.Contains(out, "<business_context_only>") || !strings.Contains(out, "</business_context_only>") {
		t.Fatalf("facts not block-labelled: %q", out)
	}
	if !strings.Contains(out, "never set a quantity, a price or a total") {
		t.Fatalf("context-only instruction missing: %q", out)
	}
	if !strings.Contains(out, "<previous_sessions>") {
		t.Fatalf("summaries not labelled: %q", out)
	}
	// Working turns must not leak into the cacheable prefix.
	if strings.Contains(out, "turn a") {
		t.Fatalf("working window leaked into the static block: %q", out)
	}
}

func TestRenderWorkingPlacesUtteranceLast(t *testing.T) {
	ctx := Build(nil, nil, []Turn{{Role: "user", Text: "pehle"}})
	got := ctx.RenderWorking("ab bolo")
	if !strings.HasSuffix(got, "user: ab bolo") {
		t.Fatalf("utterance not last: %q", got)
	}
}

func TestEmptyContextRendersNothing(t *testing.T) {
	if got := Build(nil, nil, nil).Render(); got != "" {
		t.Fatalf("empty context rendered %q", got)
	}
}

// Whatever the input, the selected facts must fit the declared budget.
func TestSelectedFactsAlwaysFitTheBudget(t *testing.T) {
	facts := make([]Fact, 0, 20)
	for i := 0; i < 20; i++ {
		facts = append(facts, Fact{
			ID:    "f",
			Fact:  strings.Repeat("shop ", 30),
			Score: 0.9,
		})
	}
	got := SelectFacts(facts, MinScore, MaxFacts, MaxFactTokens)
	if len(got) == 0 {
		t.Fatal("expected at least one fact")
	}
	used := 0
	for _, f := range got {
		used += estimateTokens(f.Fact) + 4
	}
	if used > MaxFactTokens {
		t.Fatalf("facts use %d tokens, budget is %d", used, MaxFactTokens)
	}
}
