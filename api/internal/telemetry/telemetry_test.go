package telemetry

import (
	"context"
	"testing"
)

func TestPrefixHashIgnoresDraftAndMemoryBlocks(t *testing.T) {
	ctx, _ := NewTurn(context.Background())
	tools := []map[string]any{{"name": "start_bill"}}

	base := "You are the voice assistant."
	RecordPrompt(ctx, base+"\n\nOpen draft: none", []map[string]string{{"role": "user", "content": "hello"}}, tools)
	_, first, _ := Snapshot(ctx)

	RecordPrompt(ctx, base+"\n\nOpen draft: bill · customer Shyam\n\nContext: fact one", []map[string]string{{"role": "user", "content": "a much longer conversation"}}, tools)
	_, second, _ := Snapshot(ctx)

	if first == "" || first != second {
		t.Fatalf("cacheable prefix changed: %q != %q", first, second)
	}
}

func TestPromptBytesGrowWithMessages(t *testing.T) {
	ctx, _ := NewTurn(context.Background())
	tools := []string{"tool"}
	RecordPrompt(ctx, "system", []string{"one"}, tools)
	small, _, _ := Snapshot(ctx)
	RecordPrompt(ctx, "system", []string{"one", "two", "three"}, tools)
	large, _, _ := Snapshot(ctx)
	if large <= small {
		t.Fatalf("prompt size did not grow: %d -> %d", small, large)
	}
}

func TestOutcome(t *testing.T) {
	ctx, _ := NewTurn(context.Background())
	SetOutcome(ctx, Committed)
	SetOutcome(ctx, Clarify)
	if _, _, got := Snapshot(ctx); got != Clarify {
		t.Fatalf("outcome = %q, want %q", got, Clarify)
	}
}
