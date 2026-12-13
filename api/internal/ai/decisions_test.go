package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInterpretConfirmSlangAccept(t *testing.T) {
	cases := []struct {
		name string
		p    map[string]float64
	}{
		{"haan", map[string]float64{"accept": 0.98, "reject": 0.01, "modify": 0.005, "unrelated": 0.005}},
		{"haanji", map[string]float64{"accept": 0.96, "reject": 0.02, "modify": 0.01, "unrelated": 0.01}},
		{"theek hai", map[string]float64{"accept": 0.94, "reject": 0.03, "modify": 0.02, "unrelated": 0.01}},
		{"ha ha", map[string]float64{"accept": 0.91, "reject": 0.04, "modify": 0.02, "unrelated": 0.03}},
		{"ok boss", map[string]float64{"accept": 0.93, "reject": 0.02, "modify": 0.02, "unrelated": 0.03}},
	}
	for _, c := range cases {
		d := InterpretConfirm(c.p)
		if d.Outcome != OutcomeCommit {
			t.Fatalf("%s: outcome = %s, want commit (%s)", c.name, d.Outcome, SortedProbs(c.p))
		}
	}
}

func TestInterpretConfirmReject(t *testing.T) {
	d := InterpretConfirm(map[string]float64{"accept": 0.02, "reject": 0.95, "modify": 0.02, "unrelated": 0.01})
	if d.Outcome != OutcomeReject {
		t.Fatalf("outcome = %s, want reject", d.Outcome)
	}
}

// "Nahi, 25 packet karo" must modify the draft, never commit and never reject
// the whole conversation.
func TestInterpretConfirmModify(t *testing.T) {
	d := InterpretConfirm(map[string]float64{"accept": 0.08, "reject": 0.12, "modify": 0.78, "unrelated": 0.02})
	if d.Outcome != OutcomeModify {
		t.Fatalf("outcome = %s, want modify", d.Outcome)
	}
}

// A 0.91 accept against a 0.88 reject is a coin flip. It must be disambiguated
// verbally, not committed.
func TestInterpretConfirmCloseCallDoesNotCommit(t *testing.T) {
	d := InterpretConfirm(map[string]float64{"accept": 0.52, "reject": 0.46, "modify": 0.01, "unrelated": 0.01})
	if d.Outcome == OutcomeCommit {
		t.Fatalf("close call must not commit: %s", SortedProbs(d.Probs))
	}
	if d.Outcome != OutcomeDisambiguate {
		t.Fatalf("outcome = %s, want disambiguate", d.Outcome)
	}
}

func TestInterpretConfirmBelowThresholdDisambiguates(t *testing.T) {
	d := InterpretConfirm(map[string]float64{"accept": 0.86, "reject": 0.09, "modify": 0.03, "unrelated": 0.02})
	if d.Outcome != OutcomeDisambiguate {
		t.Fatalf("outcome = %s, want disambiguate", d.Outcome)
	}
}

func TestInterpretConfirmUnrelated(t *testing.T) {
	d := InterpretConfirm(map[string]float64{"accept": 0.05, "reject": 0.05, "modify": 0.05, "unrelated": 0.85})
	if d.Outcome != OutcomeUnrelated {
		t.Fatalf("outcome = %s, want unrelated", d.Outcome)
	}
}

func TestInterpretDestructive(t *testing.T) {
	if d := InterpretDestructive(map[string]float64{"yes": 0.97}); d.Outcome != OutcomeCommit {
		t.Fatalf("yes 0.97 = %s, want commit", d.Outcome)
	}
	if d := InterpretDestructive(map[string]float64{"yes": 0.02}); d.Outcome != OutcomeReject {
		t.Fatalf("yes 0.02 = %s, want reject", d.Outcome)
	}
	// "haan" to "should I delete it later?" style ambiguity must not delete.
	if d := InterpretDestructive(map[string]float64{"yes": 0.71}); d.Outcome != OutcomeDisambiguate {
		t.Fatalf("yes 0.71 = %s, want disambiguate", d.Outcome)
	}
}

func TestInterpretEntityClearWinner(t *testing.T) {
	candidates := []string{"Shyam", "Sham", "Shyama"}
	d := InterpretEntity(map[string]float64{"shyam": 0.0, "Shyam": 0.88, "Sham": 0.07, "Shyama": 0.03, "unclear": 0.02}, candidates)
	if d.Outcome != OutcomeEntity || d.Entity != "Shyam" {
		t.Fatalf("outcome = %s entity = %q, want Shyam", d.Outcome, d.Entity)
	}
}

func TestInterpretEntityTieAsks(t *testing.T) {
	candidates := []string{"Shyam", "Sham"}
	d := InterpretEntity(map[string]float64{"Shyam": 0.44, "Sham": 0.42, "unclear": 0.14}, candidates)
	if d.Outcome != OutcomeDisambiguate {
		t.Fatalf("outcome = %s, want disambiguate", d.Outcome)
	}
}

func TestInterpretEntityNoCandidates(t *testing.T) {
	d := InterpretEntity(map[string]float64{"Shyam": 0.9}, nil)
	if d.Outcome != OutcomeUnclear {
		t.Fatalf("outcome = %s, want unclear", d.Outcome)
	}
}

func TestExtractAnswersTolerantShapes(t *testing.T) {
	bodies := []string{
		`{"answers":{"verdict":{"probabilities":{"accept":0.97,"reject":0.01}}}}`,
		`{"questions":{"verdict":{"score":{"probabilities":{"accept":0.97}}}}}`,
		`{"result":{"verdict":{"winner":"accept","confidence":0.97}}}`,
	}
	for _, body := range bodies {
		answers := extractAnswers([]byte(body))
		if len(answers) == 0 {
			t.Fatalf("no answers extracted from %s", body)
		}
		merged := map[string]float64{}
		for _, a := range answers {
			for k, v := range a {
				merged[k] = v
			}
		}
		if merged["accept"] <= 0.9 {
			t.Fatalf("accept not extracted from %s: %v", body, merged)
		}
	}
}

func TestDecisionsAskAgainstStub(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != "test-key" {
			t.Errorf("missing api key header")
		}
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_, _ = w.Write([]byte(`{"answers":{"verdict":{"probabilities":{"accept":0.97,"reject":0.01,"modify":0.01,"unrelated":0.01}}}}`))
	}))
	defer srv.Close()

	client := NewDecisions("test-key", srv.URL, "")
	dec, raw, err := client.Ask(context.Background(), GateInput{
		Kind:      GateConfirm,
		Prompt:    "Shyam ka ₹600 ka bill confirm karein?",
		Draft:     "bill · customer Shyam · 1 line(s)",
		Utterance: "haan kar do",
	})
	if err != nil {
		t.Fatalf("ask: %v", err)
	}
	if dec.Outcome != OutcomeCommit {
		t.Fatalf("outcome = %s, want commit", dec.Outcome)
	}
	if len(raw) == 0 {
		t.Fatal("raw body should be returned for debugging")
	}

	input, _ := gotBody["input"].(string)
	for _, want := range []string{"confirm karein?", "Draft on screen", "haan kar do"} {
		if !strings.Contains(input, want) {
			t.Fatalf("gate input missing %q: %s", want, input)
		}
	}
	if model, _ := gotBody["model"].(string); model != "models/gemini-decision-1" {
		t.Fatalf("model = %q, want models/gemini-decision-1", model)
	}
	if gotBody["questions"] == nil {
		t.Fatal("questions missing from request")
	}
}

// The documented closed-set response shape, exactly as the REST reference
// describes it: answers.<id>.type / .choice / .probabilities / .noul.
func TestExtractDocumentedAnswerShape(t *testing.T) {
	choice := `{"answers":{"verdict":{"type":"choice","choice":"accept","confidence":0.97,` +
		`"probabilities":{"accept":0.97,"reject":0.01,"modify":0.01,"unrelated":0.01}}}}`
	answers := extractAnswers([]byte(choice))
	if len(answers) != 1 || answers[0]["accept"] != 0.97 {
		t.Fatalf("choice answer not parsed: %v", answers)
	}

	noul := `{"answers":{"verdict":{"type":"noul","noul":0.96,"confidence":0.96}}}`
	answers = extractAnswers([]byte(noul))
	if len(answers) != 1 {
		t.Fatalf("noul answer not parsed")
	}
	dec := InterpretDestructive(answers[0])
	if dec.Outcome != OutcomeCommit {
		t.Fatalf("noul 0.96 = %s, want commit", dec.Outcome)
	}
}

func TestDecisionsAskEntityUsesCandidateCriteria(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_, _ = w.Write([]byte(`{"answers":{"entity":{"probabilities":{"Shyam":0.9,"Sham":0.05,"unclear":0.05}}}}`))
	}))
	defer srv.Close()

	client := NewDecisions("k", srv.URL, "")
	dec, _, err := client.Ask(context.Background(), GateInput{
		Kind:       GateEntity,
		Utterance:  "Shyam ka bill",
		Candidates: []string{"Shyam", "Sham"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if dec.Outcome != OutcomeEntity || dec.Entity != "Shyam" {
		t.Fatalf("outcome = %s entity = %q", dec.Outcome, dec.Entity)
	}

	q := gotBody["questions"].(map[string]any)["entity"].(map[string]any)
	criteria := q["criteria"].(map[string]any)
	if _, ok := criteria["Shyam"]; !ok {
		t.Fatalf("candidate missing from criteria: %v", criteria)
	}
	if _, ok := criteria["unclear"]; !ok {
		t.Fatalf("unclear option missing: %v", criteria)
	}
}

func TestDecisionsUnavailable(t *testing.T) {
	client := NewDecisions("", "", "")
	if client.Available() {
		t.Fatal("empty key must not be available")
	}
	if _, _, err := client.Ask(context.Background(), GateInput{Utterance: "haan"}); err == nil {
		t.Fatal("expected error without a key")
	}
}

// Phase 7 allows GOOGLE_API_KEY as the Decisions fallback, but an explicit
// DECISION_API_KEY must always win.
func TestDecisionsKeyIsExclusive(t *testing.T) {
	t.Setenv("GOOGLE_API_KEY", "general-google-key")
	t.Setenv("GOOGLE_STT_API_KEY", "stt-key")
	t.Setenv("DECISION_API_KEY", "")
	t.Setenv("DECISION_API_URL", "")
	t.Setenv("DECISION_MODEL", "")

	if c := NewDecisionsFromEnv(); !c.Available() || c.apiKey != "general-google-key" {
		t.Fatal("decisions should fall back to GOOGLE_API_KEY")
	}

	t.Setenv("DECISION_API_KEY", "decision-key")
	c := NewDecisionsFromEnv()
	if !c.Available() {
		t.Fatal("decisions should be available with DECISION_API_KEY")
	}
	if c.apiKey != "decision-key" {
		t.Fatalf("api key = %q, want the decision key", c.apiKey)
	}
	if c.model != DefaultDecisionModel {
		t.Fatalf("model = %q, want %q", c.model, DefaultDecisionModel)
	}
	if c.url != "https://generativelanguage.googleapis.com/v1beta/decisions" {
		t.Fatalf("url = %q", c.url)
	}
}
