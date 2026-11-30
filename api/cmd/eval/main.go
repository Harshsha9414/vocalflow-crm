package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"

	"vocalflow/api/internal/nlu"
)

type testCase struct {
	ID     string         `json:"id"`
	Text   string         `json:"text"`
	Intent string         `json:"intent"`
	Money  bool           `json:"money"`
	Expect map[string]any `json:"expect"`
}

type failure struct {
	id     string
	text   string
	detail string
}

func main() {
	corpus := flag.String("corpus", "eval/corpus.json", "path to the evaluation corpus")
	intentGate := flag.Float64("intent-gate", 0.92, "minimum intent accuracy")
	slotGate := flag.Float64("slot-gate", 0.90, "minimum slot accuracy")
	verbose := flag.Bool("v", false, "print every case")
	flag.Parse()

	raw, err := os.ReadFile(*corpus)
	if err != nil {
		fmt.Fprintf(os.Stderr, "eval: read corpus: %v\n", err)
		os.Exit(2)
	}

	var cases []testCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		fmt.Fprintf(os.Stderr, "eval: parse corpus: %v\n", err)
		os.Exit(2)
	}

	var (
		intentOK   int
		slotTotal  int
		slotOK     int
		moneyCases int
		moneyErrs  int
		failures   []failure
	)

	for _, c := range cases {
		p := nlu.Parse(c.Text)
		gotIntent := string(p.Intent)

		if gotIntent == c.Intent {
			intentOK++
		} else {
			failures = append(failures, failure{c.ID, c.Text, fmt.Sprintf("intent %q, want %q", gotIntent, c.Intent)})
		}

		mismatches := 0
		keys := make([]string, 0, len(c.Expect))
		for k := range c.Expect {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		for _, k := range keys {
			want := c.Expect[k]
			got := valueFor(p, c.Intent, k)
			slotTotal++
			if equal(got, want) {
				slotOK++
			} else {
				mismatches++
				failures = append(failures, failure{c.ID, c.Text, fmt.Sprintf("%s = %v, want %v", k, got, want)})
			}
		}

		if c.Money {
			moneyCases++
			if mismatches > 0 || gotIntent != c.Intent {
				moneyErrs++
			}
		}

		if *verbose {
			fmt.Printf("%-8s %-6s %s\n", c.ID, gotIntent, c.Text)
		}
	}

	intentAcc := float64(intentOK) / float64(len(cases))
	slotAcc := 1.0
	if slotTotal > 0 {
		slotAcc = float64(slotOK) / float64(slotTotal)
	}

	fmt.Printf("\ncorpus: %d cases · money-sensitive: %d\n", len(cases), moneyCases)
	fmt.Printf("intent accuracy : %.1f%% (%d/%d)  gate %.0f%%\n", intentAcc*100, intentOK, len(cases), *intentGate*100)
	fmt.Printf("slot accuracy   : %.1f%% (%d/%d)  gate %.0f%%\n", slotAcc*100, slotOK, slotTotal, *slotGate*100)
	fmt.Printf("money errors    : %d             gate 0\n", moneyErrs)

	if len(failures) > 0 {
		fmt.Println("\nfailures:")
		seen := map[string]bool{}
		for _, f := range failures {
			key := f.id + f.detail
			if seen[key] {
				continue
			}
			seen[key] = true
			fmt.Printf("  %-8s %-50s %s\n", f.id, truncate(f.text, 50), f.detail)
		}
	}

	if moneyErrs > 0 || intentAcc < *intentGate || slotAcc < *slotGate {
		fmt.Println("\nEVAL FAILED")
		os.Exit(1)
	}
	fmt.Println("\nEVAL PASSED")
}

func valueFor(p nlu.Result, intent, key string) any {
	switch intent {
	case "customer.create":
		if p.Customer == nil {
			return nil
		}
		switch key {
		case "name":
			return p.Customer.Name
		case "phone":
			return p.Customer.Phone
		case "address":
			return p.Customer.Address
		}
	case "stock.add", "stock.adjust":
		if p.Stock == nil {
			return nil
		}
		switch key {
		case "item":
			return p.Stock.ItemName
		case "qty":
			return p.Stock.Qty
		case "qty_base":
			return p.Stock.QtyBase
		case "unit":
			return p.Stock.Unit
		case "mode":
			return p.Stock.AmountMode
		case "rate_paise":
			return float64(p.Stock.RatePaise)
		case "total_paise":
			return float64(p.Stock.TotalPaise)
		case "gst":
			return float64(p.Stock.GSTRateBP)
		case "opening":
			return p.Stock.Opening
		}
	case "invoice.start":
		if p.Invoice == nil {
			return nil
		}
		switch key {
		case "name":
			return p.Invoice.CustomerName
		case "walkin":
			return p.Invoice.Walkin
		}
	case "payment.record":
		if p.Payment == nil {
			return nil
		}
		switch key {
		case "name":
			return p.Payment.CustomerName
		case "amount_paise":
			return float64(p.Payment.AmountPaise)
		case "mode":
			return p.Payment.Mode
		case "full":
			return p.Payment.FullBalance
		}
	case "ledger.query":
		if p.Ledger == nil {
			return nil
		}
		if key == "name" {
			return p.Ledger.CustomerName
		}
	case "stock.query", "sales.query", "low_stock.query":
		if p.Query == nil {
			return nil
		}
		switch key {
		case "kind":
			return string(p.Query.Kind)
		case "period":
			return p.Query.Period
		case "item":
			return p.Query.ItemName
		}
	}
	return nil
}

func equal(got, want any) bool {
	switch w := want.(type) {
	case string:
		g, ok := got.(string)
		return ok && g == w
	case bool:
		g, ok := got.(bool)
		return ok && g == w
	case float64:
		switch g := got.(type) {
		case float64:
			return math.Abs(g-w) < 1e-6
		case int64:
			return math.Abs(float64(g)-w) < 1e-6
		case int:
			return math.Abs(float64(g)-w) < 1e-6
		}
		return false
	}
	return fmt.Sprint(got) == fmt.Sprint(want)
}

func truncate(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

var _ = strings.TrimSpace
