package brain

import (
	"context"

	"vocalflow/api/internal/ai"
)

// DecisionGate adapts the Gemini Decisions client to the Gate interface. It is a
// thin mapping: the thresholds live in the ai package, where they are tested.
type DecisionGate struct {
	Client *ai.Decisions
}

// RouteTurn exposes the batched multi-question router to the brain.
func (g *DecisionGate) RouteTurn(ctx context.Context, in ai.TurnRouteInput) (ai.TurnRoute, error) {
	if g.Client == nil || !g.Client.Available() {
		return ai.TurnRoute{}, nil
	}
	route, _, err := g.Client.RouteTurn(ctx, in)
	return route, err
}

func (g *DecisionGate) Confirm(ctx context.Context, prompt, draft, utterance string) (Outcome, float64, error) {
	if g.Client == nil || !g.Client.Available() {
		return Disambiguate, 0, nil
	}
	dec, _, err := g.Client.Ask(ctx, ai.GateInput{
		Kind:      ai.GateConfirm,
		Prompt:    prompt,
		Draft:     draft,
		Utterance: utterance,
	})
	if err != nil {
		return Disambiguate, 0, err
	}

	switch dec.Outcome {
	case ai.OutcomeCommit:
		return Accept, dec.Confidence, nil
	case ai.OutcomeReject:
		return Reject, dec.Confidence, nil
	case ai.OutcomeModify:
		return Modify, dec.Confidence, nil
	case ai.OutcomeUnrelated:
		return Unrelated, dec.Confidence, nil
	default:
		return Disambiguate, dec.Confidence, nil
	}
}

func (g *DecisionGate) Destructive(ctx context.Context, prompt, utterance string) (Outcome, float64, error) {
	if g.Client == nil || !g.Client.Available() {
		return Disambiguate, 0, nil
	}
	dec, _, err := g.Client.Ask(ctx, ai.GateInput{
		Kind:      ai.GateDestructive,
		Prompt:    prompt,
		Utterance: utterance,
	})
	if err != nil {
		return Disambiguate, 0, err
	}
	switch dec.Outcome {
	case ai.OutcomeCommit:
		return Accept, dec.Confidence, nil
	case ai.OutcomeReject:
		return Reject, dec.Confidence, nil
	default:
		return Disambiguate, dec.Confidence, nil
	}
}

// Pick resolves 2–5 phonetic candidates. It returns ok=false when the model
// should ask the owner instead of guessing.
func (g *DecisionGate) Pick(ctx context.Context, candidates []string, utterance string) (string, bool, error) {
	if g.Client == nil || !g.Client.Available() || len(candidates) < 2 {
		return "", false, nil
	}
	dec, _, err := g.Client.Ask(ctx, ai.GateInput{
		Kind:       ai.GateEntity,
		Utterance:  utterance,
		Candidates: candidates,
	})
	if err != nil {
		return "", false, err
	}
	if dec.Outcome != ai.OutcomeEntity || dec.Entity == "" {
		return "", false, nil
	}
	return dec.Entity, true, nil
}
