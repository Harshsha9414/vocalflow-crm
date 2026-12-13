package verifier

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

var (
	ErrNoLines         = errors.New("verifier: the bill has no lines")
	ErrBadQuantity     = errors.New("verifier: quantity must be positive")
	ErrBadPrice        = errors.New("verifier: price must be positive")
	ErrQtyNotSpoken    = errors.New("verifier: quantity is not in what the owner said")
	ErrPriceNotSpoken  = errors.New("verifier: price is not in what the owner said")
	ErrModeUnsupported = errors.New("verifier: amount mode must be rate or total")
)

// LineInput is one bill line, reduced to what the verifier needs. It carries no
// database ids and no arithmetic of its own: totals are computed by billing.
type LineInput struct {
	ItemName      string
	Qty           float64
	Mode          string // "rate" | "total"
	RatePaise     int64
	AmountPaise   int64 // total-mode amount
	DefaultRate   int64 // the item master price, if the owner accepted it
	AcceptedPrice bool  // the owner explicitly accepted the master price
	FromDraft     bool  // the line was accepted in an earlier turn
}

// Bill is the draft as the verifier sees it.
type Bill struct {
	Customer string
	Lines    []LineInput
}

// CheckBill enforces the two rules that make model output safe to commit:
//
//  1. Every quantity must be something the owner said (or was carried over from
//     an earlier accepted line), never a number the model invented.
//  2. Every price must be either spoken, or the item master's price that the
//     owner explicitly accepted.
//
// A failure is a clarification, not a crash: the caller asks for the value.
func CheckBill(transcript string, b Bill) error {
	if len(b.Lines) == 0 {
		return ErrNoLines
	}

	for i, line := range b.Lines {
		if line.Qty <= 0 || math.IsInf(line.Qty, 0) || math.IsNaN(line.Qty) {
			return fmt.Errorf("%w: line %d", ErrBadQuantity, i+1)
		}
		if !line.FromDraft && !Contains(transcript, line.Qty) {
			return fmt.Errorf("%w: line %d, qty %g", ErrQtyNotSpoken, i+1, line.Qty)
		}

		switch line.Mode {
		case "rate":
			if line.RatePaise <= 0 {
				return fmt.Errorf("%w: line %d", ErrBadPrice, i+1)
			}
			if !line.FromDraft && !line.AcceptedPrice && !Contains(transcript, Rupees(line.RatePaise)) {
				return fmt.Errorf("%w: line %d, rate %g", ErrPriceNotSpoken, i+1, Rupees(line.RatePaise))
			}
		case "total":
			if line.AmountPaise <= 0 {
				return fmt.Errorf("%w: line %d", ErrBadPrice, i+1)
			}
			if !line.FromDraft && !line.AcceptedPrice && !Contains(transcript, Rupees(line.AmountPaise)) {
				return fmt.Errorf("%w: line %d, total %g", ErrPriceNotSpoken, i+1, Rupees(line.AmountPaise))
			}
		default:
			return fmt.Errorf("%w: line %d", ErrModeUnsupported, i+1)
		}
	}
	return nil
}

// ClarificationFor turns a verifier failure into the one question that fixes it.
// Go never guesses; it asks.
func ClarificationFor(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrQtyNotSpoken):
		return "How much? Say the quantity again."
	case errors.Is(err, ErrPriceNotSpoken):
		return "What is the rate? Say the rate, or confirm the default rate is fine."
	case errors.Is(err, ErrNoLines):
		return "Which item and how much?"
	case errors.Is(err, ErrBadQuantity):
		return "I did not understand the quantity. Say it again."
	case errors.Is(err, ErrBadPrice):
		return "I did not understand the rate. Say the rate."
	case errors.Is(err, ErrModeUnsupported):
		return "Is that the rate or the total amount?"
	default:
		return "I need more details. Say it again."
	}
}

// NormaliseName is the comparison form used for entity checks. It is not a
// matcher: the phonetic resolver in the HTTP layer still owns identity.
func NormaliseName(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}
