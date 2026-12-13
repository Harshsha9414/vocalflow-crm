package payments

import (
	"testing"
	"time"
)

func at(day int) time.Time {
	return time.Date(2026, 12, day, 10, 0, 0, 0, time.UTC)
}

func inv(id string, receivable, paid int64, issued time.Time) Invoice {
	return Invoice{ID: id, Number: "VF/" + id, Receivable: receivable, Paid: paid, IssuedAt: issued, Status: "unpaid"}
}

// conserve asserts the invariant on every scenario.
func conserve(t *testing.T, amount int64, r Result) {
	t.Helper()
	if got := r.Allocated + r.Advance + r.Uninvoiced; got != amount {
		t.Fatalf("paise not conserved: allocated %d + advance %d + uninvoiced %d = %d, want %d",
			r.Allocated, r.Advance, r.Uninvoiced, got, amount)
	}
	var sum int64
	for _, a := range r.Allocations {
		sum += a.AmountPaise
		if a.AmountPaise <= 0 {
			t.Fatalf("non-positive allocation: %+v", a)
		}
		if a.AmountPaise > a.Receivable-a.PaidBefore {
			t.Fatalf("over-allocated a bill: %+v", a)
		}
	}
	if sum != r.Allocated {
		t.Fatalf("Allocated %d does not match the sum of allocations %d", r.Allocated, sum)
	}
}

func TestSingleInvoicePartial(t *testing.T) {
	// ₹600 bill, ₹200 already paid, receipt of ₹150.
	r := Allocate(15000, 40000, []Invoice{inv("a", 60000, 20000, at(1))})
	conserve(t, 15000, r)

	if len(r.Allocations) != 1 || r.Allocations[0].AmountPaise != 15000 {
		t.Fatalf("allocations = %+v", r.Allocations)
	}
	if got := StatusAfter(r.Allocations[0].PaidBefore+r.Allocations[0].AmountPaise, 60000); got != "partial" {
		t.Fatalf("status = %q, want partial", got)
	}
	// The customer still owes money, so nothing is an advance.
	if r.Advance != 0 {
		t.Fatalf("advance = %d, want 0", r.Advance)
	}
}

func TestSingleInvoiceExact(t *testing.T) {
	r := Allocate(40000, 40000, []Invoice{inv("a", 40000, 0, at(1))})
	conserve(t, 40000, r)

	if r.Allocated != 40000 || r.Advance != 0 || r.Uninvoiced != 0 {
		t.Fatalf("unexpected result: %+v", r)
	}
	// Balance reaches zero, which is not an advance.
	if r.BalanceAfter != 0 {
		t.Fatalf("balance after = %d, want 0", r.BalanceAfter)
	}
	if got := StatusAfter(40000, 40000); got != "paid" {
		t.Fatalf("status = %q, want paid", got)
	}
}

func TestThreeInvoicesOldestFirst(t *testing.T) {
	invoices := []Invoice{
		inv("c", 30000, 0, at(3)),
		inv("a", 30000, 0, at(1)),
		inv("b", 30000, 0, at(2)),
	}
	r := Allocate(70000, 90000, invoices)
	conserve(t, 70000, r)

	if len(r.Allocations) != 3 {
		t.Fatalf("allocations = %+v", r.Allocations)
	}
	want := []struct {
		id  string
		amt int64
	}{
		{"a", 30000}, {"b", 30000}, {"c", 10000},
	}
	for i, w := range want {
		if r.Allocations[i].InvoiceID != w.id || r.Allocations[i].AmountPaise != w.amt {
			t.Fatalf("allocation %d = %+v, want id=%s amount=%d", i, r.Allocations[i], w.id, w.amt)
		}
	}
}

func TestFIFOTieBreakIsDeterministic(t *testing.T) {
	same := at(5)
	invoices := []Invoice{
		{ID: "id-b", Number: "VF/2", Receivable: 10000, IssuedAt: same, Status: "unpaid"},
		{ID: "id-a", Number: "VF/1", Receivable: 10000, IssuedAt: same, Status: "unpaid"},
	}
	r := Allocate(15000, 20000, invoices)
	conserve(t, 15000, r)

	if len(r.Allocations) != 2 {
		t.Fatalf("allocations = %+v", r.Allocations)
	}
	// Same timestamp: the lower invoice number goes first.
	if r.Allocations[0].Number != "VF/1" || r.Allocations[1].Number != "VF/2" {
		t.Fatalf("tie-break order = %+v", r.Allocations)
	}
	if r.Allocations[0].AmountPaise != 10000 || r.Allocations[1].AmountPaise != 5000 {
		t.Fatalf("amounts = %+v", r.Allocations)
	}
}

func TestOverpaymentBecomesAdvance(t *testing.T) {
	// One ₹200 bill, customer owes ₹200, receipt of ₹500 → ₹200 allocated,
	// balance goes to -₹300, which is an advance.
	r := Allocate(50000, 20000, []Invoice{inv("a", 20000, 0, at(1))})
	conserve(t, 50000, r)

	if r.Allocated != 20000 {
		t.Fatalf("allocated = %d, want 20000", r.Allocated)
	}
	if r.Advance != 30000 {
		t.Fatalf("advance = %d, want 30000", r.Advance)
	}
	if r.Uninvoiced != 0 {
		t.Fatalf("uninvoiced = %d, want 0", r.Uninvoiced)
	}
	if r.BalanceAfter != -30000 {
		t.Fatalf("balance after = %d, want -30000", r.BalanceAfter)
	}
}

// The distinction the product depends on: a receipt that does not clear the
// customer's balance settles an uninvoiced debit, and must not be called an
// advance.
func TestUnallocatedButBalanceStillPositiveIsUninvoiced(t *testing.T) {
	// No invoices, customer owes ₹1000 (opening balance), receipt of ₹400.
	r := Allocate(40000, 100000, nil)
	conserve(t, 40000, r)

	if r.Advance != 0 {
		t.Fatalf("advance = %d, want 0", r.Advance)
	}
	if r.Uninvoiced != 40000 {
		t.Fatalf("uninvoiced = %d, want 40000", r.Uninvoiced)
	}
}

func TestNoInvoicesAndBalanceCleared(t *testing.T) {
	// Customer owes exactly ₹400 with no bills: balance reaches zero, not advance.
	r := Allocate(40000, 40000, nil)
	conserve(t, 40000, r)
	if r.Uninvoiced != 40000 || r.Advance != 0 {
		t.Fatalf("result = %+v", r)
	}
}

func TestZeroAndNegativeAmounts(t *testing.T) {
	for _, amount := range []int64{0, -1, -50000} {
		r := Allocate(amount, 40000, []Invoice{inv("a", 20000, 0, at(1))})
		if len(r.Allocations) != 0 || r.Advance != 0 || r.Uninvoiced != 0 || r.Allocated != 0 {
			t.Fatalf("amount %d must be a no-op, got %+v", amount, r)
		}
	}
}

func TestPaidAndVoidInvoicesAreSkipped(t *testing.T) {
	paid := inv("paid", 20000, 20000, at(1))
	paid.Status = "paid"
	voided := inv("void", 30000, 0, at(2))
	voided.Status = "void"
	open := inv("open", 20000, 0, at(3))

	r := Allocate(15000, 70000, []Invoice{paid, voided, open})
	conserve(t, 15000, r)

	if len(r.Allocations) != 1 || r.Allocations[0].InvoiceID != "open" {
		t.Fatalf("allocations = %+v", r)
	}
}

func TestOverAllocatedRequestStopsAtDues(t *testing.T) {
	invoices := []Invoice{
		inv("a", 10000, 0, at(1)),
		inv("b", 10000, 0, at(2)),
	}
	// ₹300 offered for ₹200 of dues, with the customer owing nothing else.
	r := Allocate(30000, 20000, invoices)
	conserve(t, 30000, r)

	if r.Allocated != 20000 {
		t.Fatalf("allocated = %d, want 20000", r.Allocated)
	}
	if r.Advance != 10000 {
		t.Fatalf("advance = %d, want 10000", r.Advance)
	}
}

func TestExistingCreditIsNotCountedTwice(t *testing.T) {
	// The customer is already ₹50 in credit and pays another ₹100 with no bills.
	// The advance from THIS receipt is ₹100, not ₹150: the credit they already
	// held must not be counted a second time.
	r := Allocate(10000, -5000, nil)
	conserve(t, 10000, r)
	if r.Advance != 10000 {
		t.Fatalf("advance = %d, want 10000", r.Advance)
	}
	if r.Uninvoiced != 0 {
		t.Fatalf("uninvoiced = %d, want 0", r.Uninvoiced)
	}
	if r.BalanceAfter != -15000 {
		t.Fatalf("balance after = %d, want -15000", r.BalanceAfter)
	}
}
