package tools

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"vocalflow/api/internal/voice"
)

type ambiguousCRM struct{}

func (ambiguousCRM) FindCustomer(_ context.Context, _ string, name string) (Customer, []Customer, error) {
	if name == "Shyam" {
		return Customer{ID: "c-shyam", Name: "Shyam"}, nil, nil
	}
	// "Sham" is ambiguous between two real customers.
	return Customer{}, []Customer{
		{ID: "c-shyam", Name: "Shyam"},
		{ID: "c-shyama", Name: "Shyama"},
	}, nil
}
func (ambiguousCRM) FindItem(context.Context, string, string) (Item, []Item, error) {
	return Item{}, nil, nil
}
func (ambiguousCRM) LowStock(context.Context, string) ([]Item, error) { return nil, nil }
func (ambiguousCRM) FindInvoice(context.Context, string, string, string) (InvoiceRef, []InvoiceRef, error) {
	return InvoiceRef{}, nil, nil
}
func (ambiguousCRM) OutstandingInvoices(context.Context, string, string) ([]OpenInvoice, error) {
	return nil, nil
}
func (ambiguousCRM) FindPayment(context.Context, string, string, int64) (PaymentRef, []PaymentRef, error) {
	return PaymentRef{}, nil, nil
}

type pickingGate struct {
	pick  string
	ok    bool
	calls int
	last  []string
}

func (g *pickingGate) Pick(_ context.Context, candidates []string, _ string) (string, bool, error) {
	g.calls++
	g.last = candidates
	return g.pick, g.ok, nil
}

func newTurn(t *testing.T) (*Registry, *voice.Turn, *voice.Manager) {
	t.Helper()
	mgr := voice.NewManager(voice.NewMemStore())
	turn, _, err := mgr.Begin(context.Background(), "ses-tools")
	if err != nil {
		t.Fatal(err)
	}
	turn.SetIdentity("biz-1", "user-1")
	return &Registry{CRM: ambiguousCRM{}, Manager: mgr}, turn, mgr
}

// Sham / Shyam / Shyama: Go returns candidates, the entity gate picks, and the
// draft lands on the right customer.
func TestAmbiguousCustomerIsResolvedByTheGate(t *testing.T) {
	reg, turn, mgr := newTurn(t)
	gate := &pickingGate{pick: "Shyam", ok: true}
	reg.Entity = gate

	st, _ := mgr.Resume(context.Background(), "ses-tools")
	out, err := reg.Call(context.Background(), turn, st, "start_bill",
		json.RawMessage(`{"customer":"Sham"}`), "Sham ka bill banao")
	if err != nil {
		t.Fatalf("start_bill: %v (out=%s)", err, out)
	}
	if gate.calls != 1 {
		t.Fatalf("entity gate calls = %d, want 1", gate.calls)
	}
	if len(gate.last) != 2 || gate.last[0] != "Shyam" {
		t.Fatalf("candidates passed to the gate: %v", gate.last)
	}

	st, _ = mgr.Resume(context.Background(), "ses-tools")
	if st.Draft.CustomerName != "Shyam" || st.Draft.CustomerID != "c-shyam" {
		t.Fatalf("draft customer = %q/%q, want Shyam/c-shyam", st.Draft.CustomerName, st.Draft.CustomerID)
	}
}

// Without a gate, ambiguity must become a question, never a guess.
func TestAmbiguousCustomerWithoutGateAsks(t *testing.T) {
	reg, turn, mgr := newTurn(t)
	st, _ := mgr.Resume(context.Background(), "ses-tools")

	_, err := reg.Call(context.Background(), turn, st, "start_bill",
		json.RawMessage(`{"customer":"Sham"}`), "Sham ka bill banao")
	if err == nil {
		t.Fatal("an ambiguous customer must not be resolved silently")
	}

	st, _ = mgr.Resume(context.Background(), "ses-tools")
	if st.Draft.CustomerID != "" {
		t.Fatalf("draft was created from an ambiguous name: %+v", st.Draft)
	}
}

// Exact names still bypass the gate entirely.
func TestExactCustomerSkipsTheGate(t *testing.T) {
	reg, turn, mgr := newTurn(t)
	gate := &pickingGate{pick: "Shyama", ok: true}
	reg.Entity = gate

	st, _ := mgr.Resume(context.Background(), "ses-tools")
	if _, err := reg.Call(context.Background(), turn, st, "start_bill",
		json.RawMessage(`{"customer":"Shyam"}`), "Shyam ka bill"); err != nil {
		t.Fatal(err)
	}
	if gate.calls != 0 {
		t.Fatalf("exact match should not consult the gate, got %d calls", gate.calls)
	}
	st, _ = mgr.Resume(context.Background(), "ses-tools")
	if st.Draft.CustomerID != "c-shyam" {
		t.Fatalf("wrong customer: %+v", st.Draft)
	}
}

func (ambiguousCRM) CustomerLedger(context.Context, string, string) ([]LedgerRow, error) {
	return nil, nil
}
func (ambiguousCRM) PendingReceivables(context.Context, string, int) ([]CustomerDue, int64, error) {
	return nil, 0, nil
}
func (ambiguousCRM) TopCustomers(context.Context, string, int, string) ([]CustomerDue, error) {
	return nil, nil
}
func (ambiguousCRM) SalesInRange(context.Context, string, time.Time, time.Time) (SalesResult, error) {
	return SalesResult{}, nil
}
func (ambiguousCRM) InvoiceByNumber(context.Context, string, string) (InvoiceRef, bool, error) {
	return InvoiceRef{}, false, nil
}
