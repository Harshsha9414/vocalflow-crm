// Package payments holds the pure money rules for receipts.
//
// Allocation is the one piece of payment arithmetic that decides what a rupee
// settles. It is extracted here, with no database and no HTTP, so the legacy turn
// machine and the conversational tool layer cannot drift apart: both call
// Allocate.
package payments

import (
	"sort"
	"time"
)

// Invoice is one outstanding bill, reduced to what allocation needs.
type Invoice struct {
	ID         string
	Number     string
	Receivable int64 // total payable, in paise
	Paid       int64 // already settled, in paise
	IssuedAt   time.Time
	Status     string // "unpaid" | "partial" | "paid" | "void"
}

// Allocation is the amount of a receipt applied to one invoice.
type Allocation struct {
	InvoiceID   string
	Number      string
	AmountPaise int64
	PaidBefore  int64
	Receivable  int64
}

// Result is the whole allocation of one receipt.
//
// Conservation invariant, asserted by the tests:
//
//	Allocated + Advance + Uninvoiced == amountPaise
type Result struct {
	Allocations  []Allocation
	Allocated    int64
	Advance      int64 // settles a negative customer balance
	Uninvoiced   int64 // settles an opening balance / uninvoiced debit
	BalanceAfter int64
}

// Allocate applies amountPaise to the customer's outstanding invoices, oldest
// first, and explains whatever is left over.
//
// Uninvoiced vs advance is not "what could not be matched to a bill": it is
// defined by the customer's resulting balance. If the customer still owes money
// after the receipt, the remainder settles an uninvoiced debit; only a balance
// that goes negative is an advance. That distinction already exists in the
// product's ledger, and this function must not change it.
func Allocate(amountPaise, customerBalancePaise int64, invoices []Invoice) Result {
	if amountPaise <= 0 {
		return Result{BalanceAfter: customerBalancePaise}
	}

	// Deterministic FIFO: oldest first, then invoice number and id so two bills
	// issued in the same second still allocate in a stable order.
	sorted := make([]Invoice, len(invoices))
	copy(sorted, invoices)
	sort.SliceStable(sorted, func(i, j int) bool {
		if !sorted[i].IssuedAt.Equal(sorted[j].IssuedAt) {
			return sorted[i].IssuedAt.Before(sorted[j].IssuedAt)
		}
		if sorted[i].Number != sorted[j].Number {
			return sorted[i].Number < sorted[j].Number
		}
		return sorted[i].ID < sorted[j].ID
	})

	remaining := amountPaise
	var (
		allocations []Allocation
		allocated   int64
	)

	for _, inv := range sorted {
		if remaining <= 0 {
			break
		}
		if inv.Status == "void" || inv.Status == "paid" {
			continue
		}
		due := inv.Receivable - inv.Paid
		if due <= 0 {
			continue
		}
		amount := remaining
		if amount > due {
			amount = due
		}
		allocations = append(allocations, Allocation{
			InvoiceID:   inv.ID,
			Number:      inv.Number,
			AmountPaise: amount,
			PaidBefore:  inv.Paid,
			Receivable:  inv.Receivable,
		})
		remaining -= amount
		allocated += amount
	}

	balanceAfter := customerBalancePaise - amountPaise
	unallocated := amountPaise - allocated

	// Only a negative resulting balance is an advance, and only the part of THIS
	// receipt can be new credit. Clamping to the unallocated part matters when the
	// customer is already in credit: without it, credit they already held would be
	// counted a second time as an advance from this receipt.
	var advance int64
	if balanceAfter < 0 {
		advance = -balanceAfter
		if advance > unallocated {
			advance = unallocated
		}
	}
	uninvoiced := unallocated - advance

	return Result{
		Allocations:  allocations,
		Allocated:    allocated,
		Advance:      advance,
		Uninvoiced:   uninvoiced,
		BalanceAfter: balanceAfter,
	}
}

// StatusAfter is the invoice status once an allocation lands on it.
func StatusAfter(paid, receivable int64) string {
	if paid >= receivable {
		return "paid"
	}
	return "partial"
}
