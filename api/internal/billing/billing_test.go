package billing

import (
	"testing"
	"time"
)

func TestRateModeExclusive(t *testing.T) {
	r, err := Compute([]LineInput{{
		Name: "Chawal", Qty: 10, Unit: "kg", AmountMode: "rate", RatePaise: 1000, GSTRateBP: 500,
	}}, true, false, true)
	if err != nil {
		t.Fatal(err)
	}
	line := r.Lines[0]
	if line.TaxablePaise != 10000 || line.CGSTPaise != 250 || line.SGSTPaise != 250 || line.LineTotalPaise != 10500 {
		t.Fatalf("line: %+v", line)
	}
	if r.TotalPaise != 10500 || r.RoundOffPaise != 0 {
		t.Fatalf("totals: %+v", r)
	}
}

func TestRateModeInclusive(t *testing.T) {
	r, err := Compute([]LineInput{{
		Name: "Chawal", Qty: 10, Unit: "kg", AmountMode: "rate", RatePaise: 1050, GSTRateBP: 500,
	}}, true, true, true)
	if err != nil {
		t.Fatal(err)
	}
	line := r.Lines[0]
	if line.LineTotalPaise != 10500 {
		t.Fatalf("line total: %d", line.LineTotalPaise)
	}
	if line.TaxablePaise+line.CGSTPaise+line.SGSTPaise != 10500 {
		t.Fatalf("does not add up: %+v", line)
	}
}

func TestTotalModeExtractsTax(t *testing.T) {
	r, err := Compute([]LineInput{{
		Name: "Chawal", Qty: 3, Unit: "kg", AmountMode: "total", AmountPaise: 10000, GSTRateBP: 500,
	}}, true, false, true)
	if err != nil {
		t.Fatal(err)
	}
	line := r.Lines[0]
	if line.LineAmountPaise != 10000 || line.LineTotalPaise != 10000 {
		t.Fatalf("amount: %+v", line)
	}
	if line.TaxablePaise+line.CGSTPaise+line.SGSTPaise != 10000 {
		t.Fatalf("tax not inside total: %+v", line)
	}
	if line.RatePaise != 3333 {
		t.Fatalf("derived rate: %d", line.RatePaise)
	}
}

func TestInterStateIGST(t *testing.T) {
	r, err := Compute([]LineInput{{
		Name: "Chawal", Qty: 1, Unit: "kg", AmountMode: "rate", RatePaise: 10000, GSTRateBP: 1800,
	}}, true, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if r.CGSTPaise != 0 || r.SGSTPaise != 0 || r.IGSTPaise != 1800 {
		t.Fatalf("split: %+v", r)
	}
}

func TestNoGST(t *testing.T) {
	r, err := Compute([]LineInput{{
		Name: "Chawal", Qty: 2, Unit: "kg", AmountMode: "total", AmountPaise: 5000,
	}}, false, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if r.TaxPaise != 0 || r.TotalPaise != 5000 {
		t.Fatalf("totals: %+v", r)
	}
}

func TestRoundOff(t *testing.T) {
	r, err := Compute([]LineInput{{
		Name: "Item", Qty: 1, Unit: "piece", AmountMode: "total", AmountPaise: 10049,
	}}, false, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if r.TotalPaise%100 != 0 {
		t.Fatalf("not rounded: %d", r.TotalPaise)
	}
	if r.SubtotalPaise+r.TaxPaise+r.RoundOffPaise != r.TotalPaise {
		t.Fatalf("round off does not reconcile: %+v", r)
	}
}

func TestInvariantsAcrossCases(t *testing.T) {
	cases := []struct {
		lines   []LineInput
		incl    bool
		intra   bool
		enabled bool
	}{
		{[]LineInput{{Qty: 10, Unit: "kg", AmountMode: "rate", RatePaise: 1234, GSTRateBP: 500}}, false, true, true},
		{[]LineInput{{Qty: 3, Unit: "kg", AmountMode: "total", AmountPaise: 9999, GSTRateBP: 1200}}, true, false, true},
		{[]LineInput{
			{Qty: 1, Unit: "piece", AmountMode: "rate", RatePaise: 333, GSTRateBP: 1800},
			{Qty: 7, Unit: "kg", AmountMode: "total", AmountPaise: 12345, GSTRateBP: 500},
		}, false, true, true},
		{[]LineInput{{Qty: 2.5, Unit: "kg", AmountMode: "rate", RatePaise: 777, GSTRateBP: 0}}, true, false, true},
	}
	for i, c := range cases {
		r, err := Compute(c.lines, c.enabled, c.incl, c.intra)
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		var sum int64
		for _, l := range r.Lines {
			if l.TaxablePaise+l.CGSTPaise+l.SGSTPaise+l.IGSTPaise != l.LineTotalPaise {
				t.Fatalf("case %d line does not add up: %+v", i, l)
			}
			sum += l.LineTotalPaise
		}
		if sum != r.SubtotalPaise+r.TaxPaise {
			t.Fatalf("case %d sum mismatch: %d vs %d+%d", i, sum, r.SubtotalPaise, r.TaxPaise)
		}
		if r.SubtotalPaise+r.TaxPaise+r.RoundOffPaise != r.TotalPaise {
			t.Fatalf("case %d total mismatch: %+v", i, r)
		}
	}
}

func TestInvalidTaxRate(t *testing.T) {
	_, err := Compute([]LineInput{{
		Qty: 1, Unit: "piece", AmountMode: "rate", RatePaise: 100, GSTRateBP: 700,
	}}, true, false, true)
	if err != ErrInvalidTax {
		t.Fatalf("expected ErrInvalidTax, got %v", err)
	}
}

func TestFinancialYear(t *testing.T) {
	if got := FinancialYear(time.Date(2026, 3, 31, 0, 0, 0, 0, time.UTC)); got != "2025-26" {
		t.Errorf("31 Mar: %s", got)
	}
	if got := FinancialYear(time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)); got != "2026-27" {
		t.Errorf("1 Apr: %s", got)
	}
}

func TestInWords(t *testing.T) {
	cases := map[int64]string{
		2000000: "Twenty thousand rupees only",
		100000:  "One thousand rupees only",
		250000:  "Two thousand Five hundred rupees only",
		0:       "Zero rupees only",
		1234500: "Twelve thousand Three hundred Forty Five rupees only",
	}
	for in, want := range cases {
		if got := InWords(in); got != want {
			t.Errorf("%d: got %q want %q", in, got, want)
		}
	}
}
