package httpapi

import (
	"go.mongodb.org/mongo-driver/bson/primitive"

	"encoding/json"
	"testing"
	"vocalflow/api/internal/models"
)

// The proposal is stored in Redis as JSON between the card and the confirm. If
// the idempotency key is not serialised, the second invoice for a business
// collides on the unique index with an empty key. This pins that behaviour.
func TestInvoiceProposalKeepsIdempotencyKeyAcrossJSON(t *testing.T) {
	in := invoiceProposal{CustomerID: "c1", IdempotencyKey: "01JTEST"}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out invoiceProposal
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if out.IdempotencyKey != "01JTEST" {
		t.Fatalf("idempotency key lost: %q", out.IdempotencyKey)
	}
}

func TestMatchCustomerListFindsKnownNameBeforeItemWords(t *testing.T) {
	customers := []models.Customer{
		{ID: primitive.NewObjectID(), Name: "Sham", NameNormalized: "sham"},
		{ID: primitive.NewObjectID(), Name: "Rakesh", NameNormalized: "rakesh"},
	}
	got, candidates := matchCustomerList(customers, "Sham 10 kg wheat")
	if got == nil || got.Name != "Sham" || len(candidates) != 0 {
		t.Fatalf("got=%+v candidates=%+v", got, candidates)
	}
}

func TestShouldRefineOnlyForUncertainTranscripts(t *testing.T) {
	cases := []struct {
		text string
		mode string
		want bool
	}{
		{"A new bill for Sham for 10 kgs of wheat at 20 rupees per kg", "command", false},
		{"add customer Sham 9876543210", "command", false},
		{"aaj ki sale kitni hui", "command", false},
		{"something completely unclear", "command", true},
		{"English", "dictation", true},
	}
	for _, c := range cases {
		if got := shouldRefineTranscript(c.text, c.mode); got != c.want {
			t.Errorf("%q mode=%s: got %v want %v", c.text, c.mode, got, c.want)
		}
	}
}

func TestMatchItemFindsStapleTransliteration(t *testing.T) {
	items := []models.Item{
		{ID: primitive.NewObjectID(), Name: "Gehu", NameNormalized: "gehu"},
	}
	got, _ := matchItem(items, "Gheeun")
	if got == nil || got.Name != "Gehu" {
		t.Fatalf("got=%+v", got)
	}
	got, _ = matchItem(items, "गेहूँ")
	if got == nil || got.Name != "Gehu" {
		t.Fatalf("devanagari got=%+v", got)
	}
}
