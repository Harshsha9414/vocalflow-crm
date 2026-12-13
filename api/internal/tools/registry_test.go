package tools

import (
	"context"
	"testing"

	"vocalflow/api/internal/voice"
)

func TestProposalIDsAreSessionScoped(t *testing.T) {
	mgr := voice.NewManager(voice.NewMemStore())
	a, _, err := mgr.Begin(context.Background(), "ses-a")
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := mgr.Begin(context.Background(), "ses-b")
	if err != nil {
		t.Fatal(err)
	}

	if proposalID(a, "prop") == proposalID(b, "prop") {
		t.Fatal("proposal ids collide across sessions")
	}
	if paymentKey(a, "voice-pay", "cust-1") == paymentKey(b, "voice-pay", "cust-1") {
		t.Fatal("payment keys collide across sessions")
	}
}
