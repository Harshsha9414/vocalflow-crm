package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

// The precision gate. Gemini Decisions API answers closed-set questions in a
// single pass and returns probabilities rather than text, which is exactly what
// a confirmation gate needs: no output tokens, no generated sentence, no model
// that can invent an amount.
//
// Authentication: DECISION_API_KEY only. This key is scoped to the Decisions
// endpoint and is never shared with chat, embeddings or speech providers.
//
// This file deliberately separates transport (Decisions.Ask) from judgement
// (InterpretConfirm / InterpretDestructive / InterpretEntity). The judgement is
// pure, so it can be tested and tuned against recorded utterances without a
// network call, which is the whole point of the Phase 0 harness.

// DefaultDecisionModel is the closed-set model.
const DefaultDecisionModel = "gemini-decision-1"

// Thresholds. These are the only place a "did they mean yes?" number lives.
const (
	// CommitThreshold is the probability at which an accept commits with no
	// further speech. Below it the turn is verbally disambiguated by the
	// conversational layer instead of being committed on a guess.
	CommitThreshold = 0.90
	// MarginThreshold is how far the winner must lead the runner-up. A 0.91
	// accept against a 0.88 reject is a coin flip, not a decision.
	MarginThreshold = 0.20
	// RejectThreshold is the same rule for "no".
	RejectThreshold = 0.90
	// ModifyThreshold is lower because "modify" always routes to a human-visible
	// draft change and never commits anything on its own.
	ModifyThreshold = 0.45
	// EntityThreshold / EntityMargin govern name disambiguation.
	EntityThreshold = 0.60
	EntityMargin    = 0.25
)

// GateKind is which precision check is being asked.
type GateKind string

const (
	GateConfirm     GateKind = "confirm"
	GateDestructive GateKind = "destructive"
	GateEntity      GateKind = "entity"
)

// Outcome is what the gate concluded.
type Outcome string

const (
	OutcomeCommit       Outcome = "commit"
	OutcomeReject       Outcome = "reject"
	OutcomeModify       Outcome = "modify"
	OutcomeUnrelated    Outcome = "unrelated"
	OutcomeDisambiguate Outcome = "disambiguate"
	OutcomeEntity       Outcome = "entity"
	OutcomeUnclear      Outcome = "unclear"
)

// GateInput is everything the gate is allowed to see. The spoken prompt is
// included on purpose: "haan kar do" only means accept relative to a specific
// question, and asking the question without the prompt is how keyword-free
// confirmation turns into guessing.
type GateInput struct {
	Kind       GateKind
	Prompt     string   // the exact sentence that was spoken, e.g. "Shyam ka ₹600 ka bill confirm karein?"
	Draft      string   // compact draft summary
	Utterance  string   // what the owner just said
	Candidates []string // entity candidates, names only, never IDs
}

// Decision is the gate's answer, with the numbers that produced it kept for
// logging and for tuning the thresholds.
type Decision struct {
	Outcome    Outcome            `json:"outcome"`
	Entity     string             `json:"entity,omitempty"`
	Confidence float64            `json:"confidence"`
	Probs      map[string]float64 `json:"probabilities,omitempty"`
}

// InterpretConfirm maps the four-way confirm probabilities onto an action.
// Order matters: a clear accept wins, a clear reject wins, an explicit
// modification wins next, and anything ambiguous becomes a spoken follow-up
// rather than a commit.
func InterpretConfirm(p map[string]float64) Decision {
	a, r, m, u := prob(p, "accept"), prob(p, "reject"), prob(p, "modify"), prob(p, "unrelated")

	if a >= CommitThreshold && a-r >= MarginThreshold && a >= m && a >= u {
		return Decision{Outcome: OutcomeCommit, Confidence: a, Probs: p}
	}
	if r >= RejectThreshold && r-a >= MarginThreshold && r >= m && r >= u {
		return Decision{Outcome: OutcomeReject, Confidence: r, Probs: p}
	}
	if m >= ModifyThreshold && m >= a && m >= r {
		return Decision{Outcome: OutcomeModify, Confidence: m, Probs: p}
	}
	// A winner below threshold, or a winner with no margin, is a real
	// ambiguity: the owner said something, but not clearly enough to move money.
	if a >= r && a >= ModifyThreshold {
		return Decision{Outcome: OutcomeDisambiguate, Confidence: a, Probs: p}
	}
	if r >= a && r >= ModifyThreshold {
		return Decision{Outcome: OutcomeDisambiguate, Confidence: r, Probs: p}
	}
	return Decision{Outcome: OutcomeUnrelated, Confidence: u, Probs: p}
}

// InterpretDestructive decides an explicit yes/no for a void or delete. It uses
// the same commit threshold as money: erasing a record is not cheaper than
// creating one.
func InterpretDestructive(p map[string]float64) Decision {
	yes := prob(p, "yes")
	no := 1 - yes
	if yes >= CommitThreshold {
		return Decision{Outcome: OutcomeCommit, Confidence: yes, Probs: p}
	}
	if no >= CommitThreshold && no >= yes {
		return Decision{Outcome: OutcomeReject, Confidence: no, Probs: p}
	}
	return Decision{Outcome: OutcomeDisambiguate, Confidence: yes, Probs: p}
}

// InterpretEntity picks a name from the phonetic candidate list. It resolves
// only a clear winner; a near-tie becomes a confirmation question. Go itself
// never decides between names: that would be classification, and it is also
// exactly the Sham/Shyam mistake that produced the wrong customer.
func InterpretEntity(p map[string]float64, candidates []string) Decision {
	if len(candidates) == 0 {
		return Decision{Outcome: OutcomeUnclear, Probs: p}
	}

	best, bestP := "", 0.0
	for _, c := range candidates {
		if v := prob(p, c); v > bestP {
			best, bestP = c, v
		}
	}
	second := 0.0
	for _, c := range candidates {
		if c != best {
			if v := prob(p, c); v > second {
				second = v
			}
		}
	}

	if bestP >= EntityThreshold && bestP-second >= EntityMargin && bestP >= prob(p, "unclear") {
		return Decision{Outcome: OutcomeEntity, Entity: best, Confidence: bestP, Probs: p}
	}
	return Decision{Outcome: OutcomeDisambiguate, Confidence: bestP, Probs: p}
}

// prob reads a probability by name, tolerating the casing the API returns.
// Option names are model-facing strings ("accept", "Shyam"); we must not depend
// on the model echoing our exact casing.
func prob(p map[string]float64, key string) float64 {
	if v, ok := p[key]; ok {
		return v
	}
	lk := strings.ToLower(key)
	for k, v := range p {
		if strings.ToLower(k) == lk {
			return v
		}
	}
	return 0
}

// Decisions is the HTTP client for the closed-set model.
type Decisions struct {
	apiKey string
	url    string
	model  string
	client *http.Client
}

// NewDecisions builds the client. url overrides the endpoint; empty means the
// documented REST endpoint (POST /v1beta/decisions, model in the body). model
// overrides the default model name.
func NewDecisions(apiKey, url, model string) *Decisions {
	if strings.TrimSpace(model) == "" {
		model = DefaultDecisionModel
	}
	if strings.TrimSpace(url) == "" {
		url = "https://generativelanguage.googleapis.com/v1beta/decisions"
	}
	return &Decisions{
		apiKey: apiKey,
		url:    url,
		model:  model,
		client: &http.Client{Timeout: 4 * time.Second},
	}
}

// NewDecisionsFromEnv reads DECISION_API_KEY, falling back to GOOGLE_API_KEY
// for the Decisions endpoint only. The key is never shared with chat,
// embeddings or speech providers.
func NewDecisionsFromEnv() *Decisions {
	key := os.Getenv("DECISION_API_KEY")
	if strings.TrimSpace(key) == "" {
		key = os.Getenv("GOOGLE_API_KEY")
	}
	return NewDecisions(key, os.Getenv("DECISION_API_URL"), os.Getenv("DECISION_MODEL"))
}

func (d *Decisions) Available() bool {
	return d != nil && strings.TrimSpace(d.apiKey) != ""
}

type decisionRequest struct {
	Model     string         `json:"model"`
	Input     string         `json:"input"`
	Questions map[string]any `json:"questions"`
}

// Ask runs one gate. It returns the interpreted decision plus the raw answer
// body so the harness can show what the model actually said.
func (d *Decisions) Ask(ctx context.Context, in GateInput) (Decision, json.RawMessage, error) {
	if !d.Available() {
		return Decision{Outcome: OutcomeUnclear}, nil, fmt.Errorf("ai: decisions key not set")
	}
	body, err := json.Marshal(d.buildRequest(in))
	if err != nil {
		return Decision{Outcome: OutcomeUnclear}, nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.url, bytes.NewReader(body))
	if err != nil {
		return Decision{Outcome: OutcomeUnclear}, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", d.apiKey)

	res, err := d.client.Do(req)
	if err != nil {
		return Decision{Outcome: OutcomeUnclear}, nil, fmt.Errorf("ai: decisions request: %w", err)
	}
	defer res.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return Decision{Outcome: OutcomeUnclear}, raw, fmt.Errorf("ai: decisions status %d: %s", res.StatusCode, truncate(string(raw), 300))
	}

	answers := extractAnswers(raw)
	// The response may carry one question (the usual case) or several. Merge
	// every probability bag we can find.
	merged := map[string]float64{}
	for _, a := range answers {
		for k, v := range a {
			merged[k] = v
		}
	}

	var dec Decision
	switch in.Kind {
	case GateConfirm:
		dec = InterpretConfirm(merged)
	case GateDestructive:
		dec = InterpretDestructive(merged)
	case GateEntity:
		dec = InterpretEntity(merged, in.Candidates)
	default:
		dec = Decision{Outcome: OutcomeUnclear, Probs: merged}
	}
	return dec, raw, nil
}

func (d *Decisions) buildRequest(in GateInput) decisionRequest {
	var b strings.Builder
	if in.Prompt != "" {
		b.WriteString("Assistant just said: ")
		b.WriteString(in.Prompt)
		b.WriteString("\n")
	}
	if in.Draft != "" {
		b.WriteString("Draft on screen: ")
		b.WriteString(in.Draft)
		b.WriteString("\n")
	}
	b.WriteString("Shop owner said: ")
	b.WriteString(in.Utterance)

	questions := map[string]any{}
	var kind string

	switch in.Kind {
	case GateConfirm:
		kind = "verdict"
		questions[kind] = map[string]any{
			"type":         "choice",
			"instructions": "What does the shop owner's reply mean for the pending confirmation?",
			"criteria": map[string]string{
				"accept":    "Agrees to proceed exactly as described. Any agreement phrase, in any language or slang, counts: haan, haanji, theek hai, kar do, ok boss, bilkul, ha ha, chal jao.",
				"reject":    "Declines the pending action. nahi, ruko, mat karo, galat hai, cancel.",
				"modify":    "Agrees in principle but changes a detail: different quantity, price, item or customer.",
				"unrelated": "Asks something else entirely, or says nothing about the pending confirmation.",
			},
		}
	case GateDestructive:
		kind = "verdict"
		questions[kind] = map[string]any{
			"type": "noul",
			"instructions": "Does the shop owner explicitly agree to permanently void or delete the exact record named in the assistant's sentence? " +
				"A vague yes, a change of subject, or a question is not agreement.",
		}
	case GateEntity:
		kind = "entity"
		criteria := map[string]string{}
		for _, c := range in.Candidates {
			criteria[c] = "The owner means the customer or item named " + c + "."
		}
		criteria["unclear"] = "The owner did not clearly mean any of these, or named none of them."
		questions[kind] = map[string]any{
			"type":         "choice",
			"instructions": "Which existing name does the shop owner mean?",
			"criteria":     criteria,
		}
	}

	return decisionRequest{
		Model:     "models/" + d.model,
		Input:     b.String(),
		Questions: questions,
	}
}

// extractAnswers reads the documented shape first — {"answers": {"q1":
// {"type": "choice", "choice": "...", "probabilities": {...}}}} — and falls back
// to a tolerant walk so a small envelope change does not silently turn every
// confirmation into "unclear".
func extractAnswers(raw []byte) []map[string]float64 {
	var doc struct {
		Answers map[string]map[string]any `json:"answers"`
	}
	if err := json.Unmarshal(raw, &doc); err == nil && len(doc.Answers) > 0 {
		out := make([]map[string]float64, 0, len(doc.Answers))
		for _, answer := range doc.Answers {
			if p := probabilities(answer); p != nil {
				out = append(out, p)
			}
		}
		if len(out) > 0 {
			return out
		}
	}

	var loose any
	if err := json.Unmarshal(raw, &loose); err != nil {
		return nil
	}
	var found []map[string]float64
	var walk func(v any)
	walk = func(v any) {
		switch node := v.(type) {
		case map[string]any:
			if p := probabilities(node); p != nil {
				found = append(found, p)
				return
			}
			for _, child := range node {
				walk(child)
			}
		case []any:
			for _, child := range node {
				walk(child)
			}
		}
	}
	walk(loose)
	return found
}

// probabilities normalises the several shapes a closed-set answer may take:
// a winner plus a map, a bare probability, or a yes/no pair.
func probabilities(node map[string]any) map[string]float64 {
	out := map[string]float64{}

	if raw, ok := node["probabilities"].(map[string]any); ok {
		for k, v := range raw {
			if f, ok := toFloat(v); ok {
				out[k] = f
			}
		}
	}
	if len(out) == 0 {
		if raw, ok := node["choices"].(map[string]any); ok {
			for k, v := range raw {
				if f, ok := toFloat(v); ok {
					out[k] = f
				}
			}
		}
	}

	if f, ok := toFloat(node["probability"]); ok {
		out["yes"] = f
		out["no"] = 1 - f
	}
	// Documented noul answer: {"type":"noul","noul":0.95,"confidence":0.95}
	if f, ok := toFloat(node["noul"]); ok {
		out["yes"] = f
		out["no"] = 1 - f
	}
	if f, ok := toFloat(node["score"]); ok && len(out) == 0 {
		out["score"] = f
	}

	// A winner with no explicit distribution is still a decision; give it a
	// confidence shaped probability so the pure interpreters can read it.
	if len(out) == 0 {
		if winner, ok := node["winner"].(string); ok && winner != "" {
			conf := 1.0
			if f, ok := toFloat(node["confidence"]); ok {
				conf = f
			}
			out[winner] = conf
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

// SortedProbs renders a probability bag deterministically for logs and tests.
func SortedProbs(p map[string]float64) string {
	keys := make([]string, 0, len(p))
	for k := range p {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%.3f", k, p[k]))
	}
	return strings.Join(parts, " ")
}
