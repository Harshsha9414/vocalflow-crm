package verifier

import (
	"errors"
	"strings"
	"testing"
)

func TestNumbersHindiAndEnglish(t *testing.T) {
	cases := []struct {
		text string
		want []float64
	}{
		{"bees packet biscuits", []float64{20}},
		{"tees rupaye packet", []float64{30}},
		{"dedh kilo gehu", []float64{1.5}},
		{"sawa sau kilo chawal", []float64{125}},
		{"dhai sau rupaye", []float64{250}},
		{"paune do kilo", []float64{1.75}},
		{"do sau pachaas", []float64{250}},
		{"pandrah hazaar", []float64{15000}},
		{"1.5 kg", []float64{1.5}},
		{"२० किलो", []float64{20}},
		{"paanch kilo chawal aur do litre tel", []float64{5, 2}},
		{"chhabbis rupaye piece", []float64{26}},
		{"no numbers here", nil},
	}
	for _, c := range cases {
		got := Numbers(c.text)
		if len(got) != len(c.want) {
			t.Fatalf("%q: got %v, want %v", c.text, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("%q: got %v, want %v", c.text, got, c.want)
			}
		}
	}
}

func TestContains(t *testing.T) {
	if !Contains("bees packet daalo", 20) {
		t.Fatal("20 should be found in 'bees'")
	}
	if Contains("das packet", 20) {
		t.Fatal("20 must not be found in 'das'")
	}
	if !Contains("₹30 packet", 30) {
		t.Fatal("30 should be found next to a currency symbol")
	}
}

func TestAmountForSpeechSpeaksTwiceAbove99(t *testing.T) {
	got := AmountForSpeech(60000) // ₹600
	if !strings.Contains(got, "छह सौ") {
		t.Fatalf("missing Hindi words: %q", got)
	}
	if !strings.Contains(got, "600") {
		t.Fatalf("missing digits: %q", got)
	}

	// Below ₹99 one form is enough and shorter.
	if got := AmountForSpeech(5000); got != "50 रुपये" {
		t.Fatalf("50 rupees = %q", got)
	}
}

func TestHindiAmount(t *testing.T) {
	cases := map[int64]string{
		1:      "एक रुपये",
		20:     "बीस रुपये",
		100:    "एक सौ रुपये",
		250:    "दो सौ पचास रुपये",
		1000:   "एक हज़ार रुपये",
		15000:  "पंद्रह हज़ार रुपये",
		100000: "एक लाख रुपये",
	}
	for rupees, want := range cases {
		if got := HindiAmount(rupees); got != want {
			t.Fatalf("HindiAmount(%d) = %q, want %q", rupees, got, want)
		}
	}
}

func TestAckUsesTwoForms(t *testing.T) {
	got := Ack("Shyam", 60000, "")
	if !strings.Contains(got, "Shyam का बिल") {
		t.Fatalf("customer missing: %q", got)
	}
	if !strings.Contains(got, "छह सौ") || !strings.Contains(got, "600") {
		t.Fatalf("amount not spoken twice: %q", got)
	}
}

func TestCheckBillAcceptsSpokenValues(t *testing.T) {
	bill := Bill{
		Customer: "Shyam",
		Lines: []LineInput{{
			ItemName: "biscuits", Qty: 20, Mode: "rate", RatePaise: 3000,
		}},
	}
	if err := CheckBill("Shyam ka bill, bees packet biscuits tees rupaye", bill); err != nil {
		t.Fatalf("expected valid: %v", err)
	}
}

// The central money rule: a number the owner never said must not be committed.
func TestCheckBillRejectsInventedQuantity(t *testing.T) {
	bill := Bill{Lines: []LineInput{{ItemName: "biscuits", Qty: 25, Mode: "rate", RatePaise: 3000}}}
	err := CheckBill("bees packet biscuits tees rupaye", bill)
	if !errors.Is(err, ErrQtyNotSpoken) {
		t.Fatalf("err = %v, want ErrQtyNotSpoken", err)
	}
	if q := ClarificationFor(err); q == "" {
		t.Fatal("a verifier failure must produce a question")
	}
}

func TestCheckBillRejectsInventedPrice(t *testing.T) {
	bill := Bill{Lines: []LineInput{{ItemName: "biscuits", Qty: 20, Mode: "rate", RatePaise: 5000}}}
	err := CheckBill("bees packet biscuits tees rupaye", bill)
	if !errors.Is(err, ErrPriceNotSpoken) {
		t.Fatalf("err = %v, want ErrPriceNotSpoken", err)
	}
}

// The item master price is allowed only when the owner accepted it.
func TestCheckBillAllowsAcceptedMasterPrice(t *testing.T) {
	bill := Bill{Lines: []LineInput{{
		ItemName: "biscuits", Qty: 20, Mode: "rate", RatePaise: 2000,
		DefaultRate: 2000, AcceptedPrice: true,
	}}}
	if err := CheckBill("bees packet biscuits", bill); err != nil {
		t.Fatalf("accepted default price should pass: %v", err)
	}
}

func TestCheckBillAllowsCarriedLines(t *testing.T) {
	bill := Bill{Lines: []LineInput{{
		ItemName: "chawal", Qty: 5, Mode: "rate", RatePaise: 4000, FromDraft: true,
	}}}
	if err := CheckBill("aur do kilo chawal", bill); err != nil {
		t.Fatalf("carried line should pass: %v", err)
	}
}

func TestCheckBillTotals(t *testing.T) {
	bill := Bill{Lines: []LineInput{{
		ItemName: "tel", Qty: 2, Mode: "total", AmountPaise: 25000,
	}}}
	if err := CheckBill("do litre tel dhai sau rupaye", bill); err != nil {
		t.Fatalf("total mode should pass: %v", err)
	}
	if err := CheckBill("do litre tel", bill); !errors.Is(err, ErrPriceNotSpoken) {
		t.Fatalf("err = %v, want ErrPriceNotSpoken", err)
	}
}

func TestCheckBillEmpty(t *testing.T) {
	if err := CheckBill("kuch bhi", Bill{}); !errors.Is(err, ErrNoLines) {
		t.Fatalf("err = %v, want ErrNoLines", err)
	}
}
