package memory

import (
	"fmt"
	"strings"
	"time"
)

// SessionActivity is what Go observed being committed during one session. It is
// populated from the commit path, never from the model, so a summary can never
// contain a number the ledger does not have.
type SessionActivity struct {
	StartedAt time.Time
	Bills     []Bill
	Payments  []Payment
	Stock     int
	Notes     int
}

// Bill is one committed invoice, reduced to what a summary needs.
type Bill struct {
	Number     string
	TotalPaise int64
}

// Payment is one committed receipt.
type Payment struct {
	Customer    string
	AmountPaise int64
}

// SummaryDate is the day the summary describes. Summaries are per session, and a
// session belongs to the day it ended.
func (a SessionActivity) SummaryDate() string {
	at := a.StartedAt
	if !a.StartedAt.IsZero() {
		// Use the shop's local day as recorded by the caller.
		return at.Format("2006-01-02")
	}
	return time.Now().Format("2006-01-02")
}

// Summarise renders a compact, deterministic summary of what was actually
// committed. It returns "" when nothing was committed, so opening the voice
// console and asking a question does not push a useful historical summary out of
// the three-slot window.
//
// Format: "2026-12-10: 2 bills (₹1,840), 1 payment (₹500 from Shyam), 1 note."
func Summarise(a SessionActivity) string {
	var parts []string

	if n := len(a.Bills); n > 0 {
		var total int64
		for _, b := range a.Bills {
			total += b.TotalPaise
		}
		parts = append(parts, fmt.Sprintf("%d %s (₹%s)", n, plural(n, "bill", "bills"), IndianRupees(total)))
	}

	if n := len(a.Payments); n > 0 {
		var total int64
		for _, p := range a.Payments {
			total += p.AmountPaise
		}
		line := fmt.Sprintf("%d %s (₹%s", n, plural(n, "payment", "payments"), IndianRupees(total))
		// Name the payer only when there is exactly one, so the line stays short
		// and the amount can never be attributed to the wrong customer.
		if n == 1 && strings.TrimSpace(a.Payments[0].Customer) != "" {
			line += " from " + strings.TrimSpace(a.Payments[0].Customer)
		}
		parts = append(parts, line+")")
	}

	if a.Stock > 0 {
		parts = append(parts, fmt.Sprintf("%d stock %s", a.Stock, plural(a.Stock, "movement", "movements")))
	}
	if a.Notes > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", a.Notes, plural(a.Notes, "note", "notes")))
	}

	if len(parts) == 0 {
		return ""
	}
	return a.SummaryDate() + ": " + strings.Join(parts, ", ") + "."
}

// HasRecords reports whether the session committed anything worth summarising.
func (a SessionActivity) HasRecords() bool {
	return len(a.Bills) > 0 || len(a.Payments) > 0 || a.Stock > 0 || a.Notes > 0
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// IndianRupees formats paise as whole rupees with Indian digit grouping
// (1,84,000), which is what a shopkeeper reads.
func IndianRupees(paise int64) string {
	sign := ""
	if paise < 0 {
		sign = "-"
		paise = -paise
	}
	rupees := paise / 100
	if paise%100 != 0 {
		// Summaries stay short; round to the nearest rupee rather than printing
		// fractional money in a line meant to be skimmed.
		rupees = (paise + 50) / 100
	}

	digits := fmt.Sprintf("%d", rupees)
	if len(digits) <= 3 {
		return sign + digits
	}

	// Last three digits, then groups of two.
	head, tail := digits[:len(digits)-3], digits[len(digits)-3:]
	var groups []string
	for len(head) > 2 {
		groups = append([]string{head[len(head)-2:]}, groups...)
		head = head[:len(head)-2]
	}
	if head != "" {
		groups = append([]string{head}, groups...)
	}
	return sign + strings.Join(groups, ",") + "," + tail
}
