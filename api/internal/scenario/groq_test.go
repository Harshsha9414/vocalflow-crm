//go:build integration

package scenario

import (
	"context"
	"testing"

	"go.mongodb.org/mongo-driver/bson"

	"vocalflow/api/internal/brain"
)

// TestLiveGroqWalkthrough is a smoke test, not a strict gate: it drives the real
// model through the Shyam + Biscuits flow so JSON-schema and multi-tool-call
// quirks surface immediately. It skips without a key.
type tapChat struct {
	t     *testing.T
	inner brain.Chat
}

func (c tapChat) Complete(ctx context.Context, req brain.ChatRequest) (brain.ChatResponse, error) {
	resp, err := c.inner.Complete(ctx, req)
	if err != nil {
		return resp, err
	}
	for _, tc := range resp.ToolCalls {
		c.t.Logf("  tool -> %s %s", tc.Name, tc.Arguments)
	}
	if len(resp.ToolCalls) == 0 {
		c.t.Logf("  no tool call; content=%q", resp.Content)
	}
	return resp, nil
}

func TestLiveGroqWalkthrough(t *testing.T) {
	chat := brain.NewGroqChatFromEnv()
	if !chat.Available() {
		t.Skip("GROQ_API_KEY / LLM_API_KEY is not set")
	}

	f := newFixture(t)
	f.brain.Chat = tapChat{t: t, inner: chat}

	say := func(text string, turn int) string {
		f.turn.SetIdentity(f.bizID.Hex(), f.userID.Hex())
		st := f.state(t)
		reply, err := f.brain.Reply(context.Background(), f.turn, text, st)
		if err != nil {
			t.Fatalf("turn %d (%q): %v", turn, text, err)
		}
		t.Logf("turn %d  user=%q  bot=%q  draft=%s", turn, text, reply, st.Draft.Summary())
		return reply
	}

	// Each user utterance is its own turn, as in the gateway.
	for i, text := range []string{
		"Shyam ka bill banao",
		"bees packet biscuits, tees rupaye packet",
		"bas, pakka karo",
	} {
		turn, _, err := f.mgr.Begin(context.Background(), "ses-db")
		if err != nil {
			t.Fatal(err)
		}
		f.turn = turn
		say(text, i+1)
		if err := f.mgr.Settle(turn); err != nil {
			t.Fatal(err)
		}
	}

	turn, _, err := f.mgr.Begin(context.Background(), "ses-db")
	if err != nil {
		t.Fatal(err)
	}
	f.turn = turn
	say("haan kar do", 4)

	invoices := f.invoices(t)
	t.Logf("invoices=%d", len(invoices))
	if len(invoices) == 0 {
		t.Skipf("model did not reach finalize/confirm in this run; draft=%s", f.state(t).Draft.Summary())
	}
	if len(invoices) > 1 {
		t.Fatalf("expected at most one invoice, got %d", len(invoices))
	}
	if got := invoices[0].TotalPaise; got != 60000 {
		t.Fatalf("total = %d, want 60000", got)
	}
	if n := count(t, f.db, "stock_movements", bson.M{"type": "sale"}); n != 1 {
		t.Fatalf("sale movements = %d, want 1", n)
	}
}
