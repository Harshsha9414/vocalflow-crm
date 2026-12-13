package billing

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrInvalidLine  = errors.New("billing: invalid line")
	ErrInvalidTax   = errors.New("billing: invalid GST rate")
	ErrAmountTooBig = errors.New("billing: amount out of range")
)

var allowedRates = map[int]bool{0: true, 500: true, 1200: true, 1800: true, 2800: true}

// ValidRate reports whether bp is a GST rate this product supports. Voice
// corrections use the same allowlist as invoice lines.
func ValidRate(bp int) bool { return allowedRates[bp] }

type LineInput struct {
	ItemID      string
	Name        string
	Qty         float64
	Unit        string
	AmountMode  string // "rate" | "total"
	RatePaise   int64
	AmountPaise int64 // authoritative for total mode
	GSTRateBP   int
}

type ComputedLine struct {
	ItemID          string  `json:"item_id,omitempty"`
	Name            string  `json:"name"`
	Qty             float64 `json:"qty"`
	Unit            string  `json:"unit"`
	AmountMode      string  `json:"amount_mode"`
	RatePaise       int64   `json:"rate_paise"`
	LineAmountPaise int64   `json:"line_amount_paise"`
	RateIsDerived   bool    `json:"rate_is_derived"`
	GSTRateBP       int     `json:"gst_rate_bp"`
	TaxablePaise    int64   `json:"taxable_paise"`
	CGSTPaise       int64   `json:"cgst_paise"`
	SGSTPaise       int64   `json:"sgst_paise"`
	IGSTPaise       int64   `json:"igst_paise"`
	LineTotalPaise  int64   `json:"line_total_paise"`
}

type Result struct {
	Lines         []ComputedLine `json:"lines"`
	SubtotalPaise int64          `json:"subtotal_paise"`
	TaxPaise      int64          `json:"tax_paise"`
	CGSTPaise     int64          `json:"cgst_paise"`
	SGSTPaise     int64          `json:"sgst_paise"`
	IGSTPaise     int64          `json:"igst_paise"`
	RoundOffPaise int64          `json:"round_off_paise"`
	TotalPaise    int64          `json:"total_paise"`
}

// Compute is the only place invoice money is calculated. It is pure, so the
// invariants can be tested exhaustively.
//
// Invariants:
//   - for every line, taxable + tax == line total
//   - sum(line total) == subtotal + tax
//   - total == sum(line total) + round-off
func Compute(input []LineInput, gstEnabled, gstInclusive, intraState bool) (Result, error) {
	if len(input) == 0 {
		return Result{}, ErrInvalidLine
	}

	out := Result{Lines: make([]ComputedLine, 0, len(input))}

	for _, in := range input {
		if in.Qty <= 0 || in.Qty > 1e7 {
			return Result{}, fmt.Errorf("%w: quantity", ErrInvalidLine)
		}
		if in.RatePaise < 0 || in.AmountPaise < 0 {
			return Result{}, fmt.Errorf("%w: negative amount", ErrInvalidLine)
		}
		if in.AmountMode != "rate" && in.AmountMode != "total" {
			return Result{}, fmt.Errorf("%w: mode", ErrInvalidLine)
		}
		if gstEnabled && !allowedRates[in.GSTRateBP] {
			return Result{}, ErrInvalidTax
		}

		line := ComputedLine{
			ItemID:     in.ItemID,
			Name:       in.Name,
			Qty:        in.Qty,
			Unit:       in.Unit,
			AmountMode: in.AmountMode,
			GSTRateBP:  in.GSTRateBP,
		}

		var amount, taxable, tax int64

		switch in.AmountMode {
		case "rate":
			amount = divRound(floatToPaise(float64(in.RatePaise)*in.Qty), 1)
			line.RatePaise = in.RatePaise
			if gstEnabled && gstInclusive {
				taxable = divRound(amount*10000, int64(10000+in.GSTRateBP))
				tax = amount - taxable
				line.LineTotalPaise = amount
			} else if gstEnabled {
				taxable = amount
				tax = divRound(amount*int64(in.GSTRateBP), 10000)
				line.LineTotalPaise = amount + tax
			} else {
				taxable = amount
				line.LineTotalPaise = amount
			}
			line.LineAmountPaise = amount

		case "total":
			amount = in.AmountPaise
			line.LineAmountPaise = amount
			line.LineTotalPaise = amount
			line.RateIsDerived = true
			line.RatePaise = int64(float64(amount)/in.Qty + 0.5)
			if gstEnabled {
				// A stated total is what the customer pays: tax is inside it.
				taxable = divRound(amount*10000, int64(10000+in.GSTRateBP))
				tax = amount - taxable
			} else {
				taxable = amount
			}
		}

		if gstEnabled && tax > 0 {
			if intraState {
				line.CGSTPaise = tax / 2
				line.SGSTPaise = tax - line.CGSTPaise
			} else {
				line.IGSTPaise = tax
			}
		}

		line.TaxablePaise = taxable
		if line.LineTotalPaise > 1e12 {
			return Result{}, ErrAmountTooBig
		}

		out.SubtotalPaise += taxable
		out.TaxPaise += tax
		out.CGSTPaise += line.CGSTPaise
		out.SGSTPaise += line.SGSTPaise
		out.IGSTPaise += line.IGSTPaise
		out.Lines = append(out.Lines, line)
	}

	beforeRounding := out.SubtotalPaise + out.TaxPaise
	out.TotalPaise = divRound(beforeRounding, 100) * 100
	out.RoundOffPaise = out.TotalPaise - beforeRounding

	if out.TotalPaise <= 0 || out.TotalPaise > 1e12 {
		return Result{}, ErrAmountTooBig
	}
	return out, nil
}

func divRound(a, b int64) int64 {
	if b == 0 {
		return 0
	}
	if a >= 0 {
		return (a + b/2) / b
	}
	return (a - b/2) / b
}

func floatToPaise(v float64) int64 {
	if v >= 0 {
		return int64(v + 0.5)
	}
	return int64(v - 0.5)
}

// FinancialYear returns the Indian FY label for a date: 1 April - 31 March.
func FinancialYear(t time.Time) string {
	y := t.Year()
	if t.Month() >= time.April {
		return fmt.Sprintf("%d-%02d", y, (y+1)%100)
	}
	return fmt.Sprintf("%d-%02d", y-1, y%100)
}

func InvoiceNumber(prefix, fy string, seq int) string {
	if prefix == "" {
		prefix = "VF"
	}
	return fmt.Sprintf("%s/%s/%04d", strings.ToUpper(prefix), fy, seq)
}

// --- amount in words (Indian numbering) ----------------------------------

var ones = []string{
	"", "One", "Two", "Three", "Four", "Five", "Six", "Seven", "Eight", "Nine",
	"Ten", "Eleven", "Twelve", "Thirteen", "Fourteen", "Fifteen", "Sixteen",
	"Seventeen", "Eighteen", "Nineteen",
}

var tens = []string{
	"", "", "Twenty", "Thirty", "Forty", "Fifty", "Sixty", "Seventy", "Eighty", "Ninety",
}

// InWords renders paise as Indian-numbered rupees, e.g.
// 2000000 -> "Twenty thousand rupees only".
func InWords(paise int64) string {
	if paise < 0 {
		return "Minus " + InWords(-paise)
	}
	rupees := paise / 100
	frac := paise % 100

	var parts []string
	if rupees == 0 {
		parts = append(parts, "Zero")
	} else {
		parts = append(parts, indianWords(rupees)...)
	}
	words := strings.Join(parts, " ") + " rupees"
	if frac > 0 {
		words += " and " + strings.Join(indianWords(frac), " ") + " paise"
	}
	return words + " only"
}

func indianWords(n int64) []string {
	if n == 0 {
		return nil
	}
	type unit struct {
		value int64
		name  string
	}
	units := []unit{
		{10000000, "crore"},
		{100000, "lakh"},
		{1000, "thousand"},
		{100, "hundred"},
	}

	var out []string
	for _, u := range units {
		if n >= u.value {
			q := n / u.value
			n = n % u.value
			out = append(out, belowHundred(q)...)
			out = append(out, u.name)
		}
	}
	if n > 0 {
		out = append(out, belowHundred(n)...)
	}
	return out
}

func belowHundred(n int64) []string {
	if n == 0 {
		return nil
	}
	if n < 20 {
		return []string{ones[n]}
	}
	if n < 100 {
		word := tens[n/10]
		if n%10 > 0 {
			return []string{word, ones[n%10]}
		}
		return []string{word}
	}
	return []string{ones[0]}
}
