package nlu

import "testing"

func TestSalesQuery(t *testing.T) {
	cases := map[string]string{
		"aaj ki sale kitni hui":    "today",
		"is mahine ki bikri batao": "month",
		"kal ki sale":              "yesterday",
		"this week sales":          "week",
	}
	for in, period := range cases {
		p := Parse(in)
		if p.Intent != IntentSalesQuery {
			t.Errorf("%q: intent %q", in, p.Intent)
			continue
		}
		if p.Query == nil || p.Query.Period != period {
			t.Errorf("%q: %+v", in, p.Query)
		}
	}
}

func TestStockQuery(t *testing.T) {
	cases := map[string]string{
		"kitna gehu bacha hai":   "Gehu",
		"chawal ka stock batao":  "Chawal",
		"how much sugar is left": "Sugar",
	}
	for in, item := range cases {
		p := Parse(in)
		if p.Intent != IntentStockQuery {
			t.Errorf("%q: intent %q", in, p.Intent)
			continue
		}
		if p.Query == nil || p.Query.ItemName != item {
			t.Errorf("%q: %+v", in, p.Query)
		}
	}
}

func TestLowStockQuery(t *testing.T) {
	for _, in := range []string{"kya khatam ho raha hai", "low stock batao", "क्या खत्म हो रहा है"} {
		p := Parse(in)
		if p.Intent != IntentLowStockQuery {
			t.Errorf("%q: intent %q", in, p.Intent)
		}
	}
}

func TestLedgerBeatsQuery(t *testing.T) {
	p := Parse("Rakesh ka kitna baaki hai")
	if p.Intent != IntentLedgerQuery {
		t.Fatalf("intent %q", p.Intent)
	}
}
