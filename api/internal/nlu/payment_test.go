package nlu

import "testing"

func TestPaymentParsing(t *testing.T) {
	cases := []struct {
		in     string
		name   string
		amount int64
		mode   string
		full   bool
	}{
		{"Rakesh ne das hazaar jama kiye", "Rakesh", 1000000, "cash", false},
		{"Rakesh se 5000 rupaye mile", "Rakesh", 500000, "cash", false},
		{"payment 2500 from Sunita via upi", "Sunita", 250000, "upi", false},
		{"Mohan ne poora paisa de diya", "Mohan", 0, "cash", true},
	}
	for _, c := range cases {
		p := Parse(c.in)
		if p.Intent != IntentPaymentRecord {
			t.Errorf("%q: intent %q", c.in, p.Intent)
			continue
		}
		if p.Payment == nil {
			t.Errorf("%q: nil payment", c.in)
			continue
		}
		if p.Payment.CustomerName != c.name || p.Payment.AmountPaise != c.amount ||
			p.Payment.Mode != c.mode || p.Payment.FullBalance != c.full {
			t.Errorf("%q: got %+v", c.in, p.Payment)
		}
	}
}

func TestLedgerQueryParsing(t *testing.T) {
	cases := map[string]string{
		"Rakesh ka kitna baaki hai": "Rakesh",
		"Sunita ka balance batao":   "Sunita",
		"Mohan ka bakaya":           "Mohan",
	}
	for in, want := range cases {
		p := Parse(in)
		if p.Intent != IntentLedgerQuery {
			t.Errorf("%q: intent %q", in, p.Intent)
			continue
		}
		if p.Ledger == nil || p.Ledger.CustomerName != want {
			t.Errorf("%q: got %+v", in, p.Ledger)
		}
	}
}

func TestPaymentDoesNotStealInvoiceStart(t *testing.T) {
	if p := Parse("Rakesh ka bill banao"); p.Intent != IntentInvoiceStart {
		t.Fatalf("bill start: %q", p.Intent)
	}
}
