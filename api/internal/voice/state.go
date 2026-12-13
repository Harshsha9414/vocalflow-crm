// Package voice holds the conversational turn state machine: the draft the
// owner is building, the confirmation gate that is open (if any), the monotonic
// turn sequence used for barge-in, and the snapshot that is restored when a
// turn is superseded.
//
// This package contains no language understanding. It stores what other layers
// decided and protects it from races. All money stays in integer paise and all
// quantities stay decimal strings, matching the accounting core.
package voice

import (
	"fmt"
	"strings"
	"time"
)

// DraftLine is one line of a bill being built. It is intentionally identical in
// shape to what the accounting core accepts: paise integers, decimal strings.
type DraftLine struct {
	ItemID     string `json:"item_id,omitempty"`
	ItemName   string `json:"item_name"`
	Qty        string `json:"qty"`
	Unit       string `json:"unit,omitempty"`
	AmountMode string `json:"amount_mode,omitempty"` // "rate" | "total" | ""
	RatePaise  int64  `json:"rate_paise,omitempty"`
	TotalPaise int64  `json:"total_paise,omitempty"`
	GSTRateBP  int    `json:"gst_rate_bp,omitempty"`
}

// Draft is the work in progress the owner is talking about. Only one draft is
// open per session: a bill, a stock movement, a payment or a new customer.
type Draft struct {
	Kind         string      `json:"kind"` // "" | bill | stock | payment | customer
	CustomerID   string      `json:"customer_id,omitempty"`
	CustomerName string      `json:"customer_name,omitempty"`
	Walkin       bool        `json:"walkin,omitempty"`
	Lines        []DraftLine `json:"lines,omitempty"`
	PaymentPaise int64       `json:"payment_paise,omitempty"`
	PaymentMode  string      `json:"payment_mode,omitempty"`
	// A payment draft freezes the allocation the owner is confirming. The commit
	// path writes exactly this plan; it never re-derives one.
	PaymentAllocations []DraftPaymentAllocation `json:"payment_allocations,omitempty"`
	AdvancePaise       int64                    `json:"advance_paise,omitempty"`
	UninvoicedPaise    int64                    `json:"uninvoiced_paise,omitempty"`
	PaymentKey         string                   `json:"payment_key,omitempty"`

	// A memory draft is a fact awaiting confirmation, quoted verbatim.
	MemoryFact      string `json:"memory_fact,omitempty"`
	MemoryCategory  string `json:"memory_category,omitempty"`
	MemoryEntityRef string `json:"memory_entity_ref,omitempty"`

	// A customer draft carries the details to create, before a record exists.
	NewCustomerPhone   string `json:"new_customer_phone,omitempty"`
	NewCustomerAddress string `json:"new_customer_address,omitempty"`

	// A customer-update draft carries only the fields the owner wants to change.
	UpdateCustomerID        string `json:"update_customer_id,omitempty"`
	UpdateCustomerName      string `json:"update_customer_name,omitempty"`
	UpdateCustomerPhone     string `json:"update_customer_phone,omitempty"`
	UpdateCustomerAddress   string `json:"update_customer_address,omitempty"`
	UpdateCustomerGSTIN     string `json:"update_customer_gstin,omitempty"`
	UpdateCustomerStateCode string `json:"update_customer_state_code,omitempty"`

	// An item-update draft carries only the fields to change.
	UpdateItemID            string   `json:"update_item_id,omitempty"`
	UpdateItemName          string   `json:"update_item_name,omitempty"`
	UpdateItemUnit          string   `json:"update_item_unit,omitempty"`
	UpdateSellPricePaise    *int64   `json:"update_sell_price_paise,omitempty"`
	UpdateCostPricePaise    *int64   `json:"update_cost_price_paise,omitempty"`
	UpdateGSTRateBP         *int     `json:"update_gst_rate_bp,omitempty"`
	UpdateLowStockThreshold *float64 `json:"update_low_stock_threshold,omitempty"`
	UpdateItemAliases       []string `json:"update_item_aliases,omitempty"`

	// A stock draft is a single movement, not a list.
	StockItemID    string  `json:"stock_item_id,omitempty"`
	StockItemName  string  `json:"stock_item_name,omitempty"`
	StockQty       float64 `json:"stock_qty,omitempty"`
	StockUnit      string  `json:"stock_unit,omitempty"`
	StockRatePaise int64   `json:"stock_rate_paise,omitempty"`
	StockOpening   bool    `json:"stock_opening,omitempty"`
	Note           string  `json:"note,omitempty"`
	// Said accumulates the owner's own words for this draft. The verifier checks
	// model-produced numbers against it, so a value can never be committed unless
	// it was actually spoken somewhere in the draft's life.
	Said string `json:"said,omitempty"`
}

func (d Draft) Empty() bool {
	return d.Kind == "" && len(d.Lines) == 0 && d.CustomerID == "" &&
		d.CustomerName == "" && d.PaymentPaise == 0 && d.Note == ""
}

// DraftPaymentAllocation is one invoice line of a payment being confirmed.
type DraftPaymentAllocation struct {
	InvoiceID   string `json:"invoice_id"`
	Number      string `json:"number"`
	AmountPaise int64  `json:"amount_paise"`
	PaidBefore  int64  `json:"paid_before"`
	Receivable  int64  `json:"receivable"`
}

// Pending is an open confirmation gate. It is created by Go whenever a draft
// mutation produces something the owner must approve, and it is the only thing
// that routes the next turn to the precision gate. The model never creates,
// extends or dismisses it.
type Pending struct {
	Kind        string   `json:"kind"` // bill.commit | invoice.void | payment.void | delete
	ProposalID  string   `json:"proposal_id"`
	TargetID    string   `json:"target_id,omitempty"`
	Prompt      string   `json:"prompt"`      // the exact sentence that was spoken
	Destructive bool     `json:"destructive"` // void / delete: needs its own explicit yes
	Candidates  []string `json:"candidates,omitempty"`
	OpenedSeq   int64    `json:"opened_seq"`
	DraftVer    int64    `json:"draft_version"` // draft version this gate describes
}

// Committed counts what this session actually wrote, so the Tier 3 summary is
// generated from records rather than from narration.
type Committed struct {
	Bills            int       `json:"bills,omitempty"`
	BillsTotal       int64     `json:"bills_total,omitempty"`
	Payments         int       `json:"payments,omitempty"`
	PaymentsTotal    int64     `json:"payments_total,omitempty"`
	LastPayer        string    `json:"last_payer,omitempty"`
	LastKind         string    `json:"last_kind,omitempty"` // bill | payment | composite
	LastID           string    `json:"last_id,omitempty"`
	LastNumber       string    `json:"last_number,omitempty"`
	LastAmountPaise  int64     `json:"last_amount_paise,omitempty"`
	LastCustomerName string    `json:"last_customer_name,omitempty"`
	LastAt           time.Time `json:"last_at,omitempty"`
	Stock            int       `json:"stock,omitempty"`
	Notes            int       `json:"notes,omitempty"`
}

// TurnRecord is one trimmed exchange, kept only for conversational continuity.
type TurnRecord struct {
	Role string `json:"role"` // user | bot
	Text string `json:"text"`
}

// Base is the draft a turn started from. Begin records it, Settle clears it, and
// Rollback restores it.
//
// It closes one specific race. Turn 1 mutates the draft; the owner interrupts;
// Turn 2 begins. If Turn 2 simply inherited the current draft it would inherit
// Turn 1's abandoned work, and Turn 1's later rollback could then erase Turn 2's
// changes. With Base, an unsettled Turn 1 is rolled back *by Turn 2's Begin*,
// before Turn 2 reads anything.
type Base struct {
	Seq     int64        `json:"seq"`
	Draft   Draft        `json:"draft"`
	Pending *Pending     `json:"pending,omitempty"`
	Recent  []TurnRecord `json:"recent,omitempty"`
}

// State is the whole per-session conversation state.
//
// Version      — CAS counter, incremented on every write.
// Seq          — the newest turn that claimed the session.
// MutationSeq  — the last turn that actually changed the draft.
// Base         — the starting draft of the newest turn that has not settled.
type State struct {
	Version     int64        `json:"version"`
	Seq         int64        `json:"seq"`
	MutationSeq int64        `json:"mutation_seq"`
	Base        *Base        `json:"base,omitempty"`
	Draft       Draft        `json:"draft"`
	Pending     *Pending     `json:"pending,omitempty"`
	Recent      []TurnRecord `json:"recent,omitempty"`
	Committed   *Committed   `json:"committed,omitempty"`
	UpdatedAt   time.Time    `json:"updated_at"`
}

func cloneDraft(d Draft) Draft {
	if d.Lines != nil {
		d.Lines = append([]DraftLine(nil), d.Lines...)
	}
	return d
}

func clonePending(p *Pending) *Pending {
	if p == nil {
		return nil
	}
	c := *p
	if p.Candidates != nil {
		c.Candidates = append([]string(nil), p.Candidates...)
	}
	return &c
}

func cloneRecent(r []TurnRecord) []TurnRecord {
	if r == nil {
		return nil
	}
	return append([]TurnRecord(nil), r...)
}

// Summary is the compact, prompt-safe description of the draft. It states what
// is known and never computes money: totals are the accounting core's job.
func (d Draft) Summary() string {
	if d.Empty() {
		return "no draft"
	}
	parts := make([]string, 0, 4)
	if d.Kind != "" {
		parts = append(parts, d.Kind)
	}
	switch {
	case d.Walkin:
		parts = append(parts, "cash customer")
	case d.CustomerName != "":
		parts = append(parts, "customer "+d.CustomerName)
	}
	if len(d.Lines) > 0 {
		parts = append(parts, fmt.Sprintf("%d line(s)", len(d.Lines)))
	}
	if d.StockItemName != "" {
		parts = append(parts, "item "+d.StockItemName)
	}
	if d.PaymentPaise > 0 {
		parts = append(parts, fmt.Sprintf("payment ₹%s", rupees(d.PaymentPaise)))
	}
	if d.Note != "" {
		parts = append(parts, "note")
	}
	return strings.Join(parts, " · ")
}

// LinesSummary describes each line for the spoken confirmation and for the
// model's context. Money is formatted for speech, never recomputed here.
func (d Draft) LinesSummary() string {
	if len(d.Lines) == 0 {
		return ""
	}
	out := make([]string, 0, len(d.Lines))
	for _, l := range d.Lines {
		seg := strings.TrimSpace(l.Qty + " " + l.Unit + " " + l.ItemName)
		switch {
		case l.AmountMode == "rate" && l.RatePaise > 0:
			seg += " @ ₹" + rupees(l.RatePaise)
		case l.AmountMode == "total" && l.TotalPaise > 0:
			seg += " = ₹" + rupees(l.TotalPaise) + " total"
		}
		out = append(out, seg)
	}
	return strings.Join(out, "; ")
}

// AppendRecent keeps a bounded tail of the conversation. The bound is what keeps
// prompt cost flat across a long session.
func AppendRecent(st *State, rec TurnRecord, keep int) {
	if keep <= 0 {
		keep = 3
	}
	rec.Text = TrimWords(rec.Text, 18)
	st.Recent = append(st.Recent, rec)
	if len(st.Recent) > keep {
		st.Recent = st.Recent[len(st.Recent)-keep:]
	}
}

// TrimWords shortens a sentence for prompt injection without cutting mid-word.
func TrimWords(s string, max int) string {
	fields := strings.Fields(strings.TrimSpace(s))
	if len(fields) <= max {
		return strings.Join(fields, " ")
	}
	return strings.Join(fields[:max], " ") + "…"
}

// rupees renders paise with two decimals for speech and cards. It is display
// only; the authoritative value is the integer.
func rupees(paise int64) string {
	sign := ""
	if paise < 0 {
		sign = "-"
		paise = -paise
	}
	return fmt.Sprintf("%s%d.%02d", sign, paise/100, paise%100)
}
