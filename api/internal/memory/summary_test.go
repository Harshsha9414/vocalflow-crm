package memory

import (
	"testing"
	"time"
)

func day() time.Time { return time.Date(2026, 12, 10, 18, 30, 0, 0, time.UTC) }

func TestSummariseBillsAndPayment(t *testing.T) {
	got := Summarise(SessionActivity{
		StartedAt: day(),
		Bills: []Bill{
			{Number: "VF/1", TotalPaise: 120000},
			{Number: "VF/2", TotalPaise: 64000},
		},
		Payments: []Payment{{Customer: "Shyam", AmountPaise: 50000}},
	})
	want := "2026-12-10: 2 bills (₹1,840), 1 payment (₹500 from Shyam)."
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// An empty session must not produce a summary, so it cannot push useful history
// out of the three-slot window.
func TestSummariseEmptySessionIsSkipped(t *testing.T) {
	if got := Summarise(SessionActivity{StartedAt: day()}); got != "" {
		t.Fatalf("empty session produced %q", got)
	}
	if (SessionActivity{}).HasRecords() {
		t.Fatal("empty activity reports records")
	}
}

func TestSummariseMultiplePayersOmitsOneName(t *testing.T) {
	got := Summarise(SessionActivity{
		StartedAt: day(),
		Payments: []Payment{
			{Customer: "Shyam", AmountPaise: 10000},
			{Customer: "Ramesh", AmountPaise: 25000},
		},
	})
	if got != "2026-12-10: 2 payments (₹350)." {
		t.Fatalf("got %q", got)
	}
}

func TestSummariseStockAndNotes(t *testing.T) {
	got := Summarise(SessionActivity{StartedAt: day(), Stock: 1, Notes: 2})
	if got != "2026-12-10: 1 stock movement, 2 notes." {
		t.Fatalf("got %q", got)
	}
}

func TestIndianRupeesGrouping(t *testing.T) {
	cases := map[int64]string{
		0:          "0",
		50000:      "500",
		184000:     "1,840",
		18400000:   "1,84,000",
		1000000000: "1,00,00,000",
	}
	for paise, want := range cases {
		if got := IndianRupees(paise); got != want {
			t.Fatalf("IndianRupees(%d) = %q, want %q", paise, got, want)
		}
	}
}

// The summary is generated from records, so it can never state an amount that is
// not in them: same inputs, same output, always.
func TestSummariseIsDeterministic(t *testing.T) {
	a := SessionActivity{StartedAt: day(), Bills: []Bill{{TotalPaise: 150000}}}
	if Summarise(a) != Summarise(a) {
		t.Fatal("summary is not deterministic")
	}
}
