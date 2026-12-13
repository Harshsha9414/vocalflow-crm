// Package tools is the only surface a language model may act through.
//
// Every write tool mutates the open draft. None of them can reach MongoDB: the
// commit function lives in a different package and is not part of this registry,
// so a hallucinated tool call has nothing to write to.
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"vocalflow/api/internal/billing"
	"vocalflow/api/internal/memory"
	"vocalflow/api/internal/payments"
	"vocalflow/api/internal/validate"
	"vocalflow/api/internal/voice"
)

// Item and Customer are the read-side shapes the model may see. They carry no
// business_id and no repository handle.
type Item struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Unit         string  `json:"unit"`
	SellingPaise int64   `json:"selling_paise"`
	StockQty     float64 `json:"stock_qty"`
	LowAt        float64 `json:"low_at"`
}

type Customer struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Phone        string `json:"phone,omitempty"`
	BalancePaise int64  `json:"balance_paise"`
}

// CRM is the read-only view of the shop. It is implemented over the existing
// repository; the tool registry never sees a write method.
type CRM interface {
	FindCustomer(ctx context.Context, businessID, name string) (Customer, []Customer, error)
	FindItem(ctx context.Context, businessID, name string) (Item, []Item, error)
	LowStock(ctx context.Context, businessID string) ([]Item, error)
	FindInvoice(ctx context.Context, businessID, number, customer string) (InvoiceRef, []InvoiceRef, error)
	OutstandingInvoices(ctx context.Context, businessID, customerID string) ([]OpenInvoice, error)
	FindPayment(ctx context.Context, businessID, customerID string, amountPaise int64) (PaymentRef, []PaymentRef, error)

	CustomerLedger(ctx context.Context, businessID, customerID string) ([]LedgerRow, error)
	PendingReceivables(ctx context.Context, businessID string, limit int) ([]CustomerDue, int64, error)
	TopCustomers(ctx context.Context, businessID string, limit int, by string) ([]CustomerDue, error)
	SalesInRange(ctx context.Context, businessID string, from, to time.Time) (SalesResult, error)
	InvoiceByNumber(ctx context.Context, businessID, number string) (InvoiceRef, bool, error)
}

// LedgerRow is one append-only ledger entry as the model may see it.
type LedgerRow struct {
	EntryType   string    `json:"entry_type"`
	Reason      string    `json:"reason,omitempty"`
	AmountPaise int64     `json:"amount_paise"`
	CreatedAt   time.Time `json:"created_at"`
}

type CustomerDue struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	DuePaise int64  `json:"due_paise"`
}

type SalesResult struct {
	TotalPaise int64 `json:"total_paise"`
	Count      int64 `json:"count"`
	// PaidPaise is what the period's bills already received; UdhaarPaise is
	// the rest of the period's bills. ReceivedPaise is money actually
	// received in the period across all payments (any mode, void excluded).
	PaidPaise     int64 `json:"paid_paise"`
	UdhaarPaise   int64 `json:"udhaar_paise"`
	ReceivedPaise int64 `json:"received_paise"`
}

// PaymentRef is the only receipt shape the model sees.
type PaymentRef struct {
	ID          string    `json:"id"`
	AmountPaise int64     `json:"amount_paise"`
	Mode        string    `json:"mode"`
	ReceivedAt  time.Time `json:"received_at"`
}

// OpenInvoice is one unpaid or partial bill, enough to allocate a receipt.
type OpenInvoice struct {
	ID              string    `json:"id"`
	Number          string    `json:"number"`
	ReceivablePaise int64     `json:"receivable_paise"`
	PaidPaise       int64     `json:"paid_paise"`
	IssuedAt        time.Time `json:"issued_at"`
	Status          string    `json:"status"`
}

// InvoiceRef is the only invoice shape the model sees. It carries no ledger and
// no internal fields.
type InvoiceRef struct {
	ID           string `json:"id"`
	Number       string `json:"number"`
	CustomerName string `json:"customer_name"`
	Status       string `json:"status"`
	TotalPaise   int64  `json:"total_paise"`
	PaidPaise    int64  `json:"paid_paise"`
}

type Spec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// registry-owned argument shapes. Keeping them typed means a model cannot smuggle
// an id or a price where the schema does not allow one.
type startBillArgs struct {
	Customer string `json:"customer"`
	Walkin   bool   `json:"walkin"`
}

type addItemArgs struct {
	Item     string  `json:"item"`
	Qty      float64 `json:"qty"`
	Unit     string  `json:"unit"`
	Rate     int64   `json:"rate_paise"`
	Total    int64   `json:"total_paise"`
	Mode     string  `json:"mode"`
	UsePrice bool    `json:"use_master_price"`
}

type setCustomerArgs struct {
	Customer string `json:"customer"`
}

type updateLineArgs struct {
	Item  string   `json:"item"`
	Qty   *float64 `json:"qty"`
	Rate  *int64   `json:"rate_paise"`
	Total *int64   `json:"total_paise"`
}

type finalizeArgs struct {
	Prompt string `json:"prompt"`
}

// EntityGate decides between phonetic candidates. It is implemented by the
// Decisions choice gate; production code never picks by string distance.
type EntityGate interface {
	Pick(ctx context.Context, candidates []string, utterance string) (string, bool, error)
}

// Memory is the semantic store as the tool layer sees it: read and delete only.
// Saving goes through the brain's confirmation gate, never directly from a tool.
type Memory interface {
	Retrieve(ctx context.Context, businessID, query string, limit int) []memory.Fact
	Forget(ctx context.Context, businessID, memoryID string) error
}

type Registry struct {
	CRM     CRM
	Manager *voice.Manager
	Entity  EntityGate
	Memory  Memory
}

// latinName rejects Devanagari (or any non-Latin) script in stored names.
// Names are data matched by the resolver, and cross-script search does not
// exist yet, so a name stored as "अमन" would be invisible to the query "aman".
func latinName(kind, name string) error {
	for _, r := range name {
		if r >= 0x0900 && r <= 0x097F {
			return fmt.Errorf("%s names must be written in English letters; rewrite %q as romanised Hindi, e.g. aman", kind, name)
		}
	}
	return nil
}

// answeringJustAsked reports whether the owner's current utterance answers a
// candidate question the assistant itself asked last turn: the most recent
// assistant reply already named every candidate. A repeated exact name is then
// a choice, not a fresh ambiguity.
func (r *Registry) answeringJustAsked(ctx context.Context, turn *voice.Turn, cands []Customer) bool {
	if r.Manager == nil || turn == nil || len(cands) < 2 {
		return false
	}
	st, err := r.Manager.Resume(ctx, turn.SessionID())
	if err != nil {
		return false
	}
	for i := len(st.Recent) - 1; i >= 0; i-- {
		rec := st.Recent[i]
		if rec.Role != "assistant" || strings.TrimSpace(rec.Text) == "" {
			continue
		}
		lower := strings.ToLower(rec.Text)
		for _, c := range cands {
			if !strings.Contains(lower, strings.ToLower(c.Name)) {
				return false
			}
		}
		return true
	}
	return false
}

// resolveCustomer returns an exact customer, or asks the entity gate to choose
// when the resolver produced 2–5 plausible names. An exact name that is also
// the prefix of another customer ("aman" with "aman sharma" also present) is
// never silently resolved — unless the owner is answering the very question
// the assistant asked last turn, in which case the repeated name is their
// choice.
func (r *Registry) resolveCustomer(ctx context.Context, turn *voice.Turn, name, utterance string) (Customer, []Customer, error) {
	businessID := ""
	if turn != nil {
		businessID = turn.BusinessID()
	}
	exact, candidates, err := r.CRM.FindCustomer(ctx, businessID, name)
	if err != nil || exact.ID != "" || len(candidates) < 2 || r.Entity == nil {
		return exact, candidates, err
	}
	lower := strings.ToLower(strings.TrimSpace(name))
	for i, c := range candidates {
		if strings.EqualFold(strings.TrimSpace(c.Name), lower) {
			if r.answeringJustAsked(ctx, turn, candidates) {
				// The owner is answering the question we just asked.
				return candidates[i], nil, nil
			}
			return exact, candidates, nil
		}
	}
	picked, ok, err := r.Entity.Pick(ctx, candidateNames(candidates), utterance)
	if err != nil || !ok {
		return exact, candidates, err
	}
	for _, c := range candidates {
		if c.Name == picked {
			return c, nil, nil
		}
	}
	return exact, candidates, nil
}

func (r *Registry) resolveItem(ctx context.Context, businessID, name, utterance string) (Item, []Item, error) {
	exact, candidates, err := r.CRM.FindItem(ctx, businessID, name)
	if err != nil || exact.ID != "" || len(candidates) < 2 || r.Entity == nil {
		return exact, candidates, err
	}
	picked, ok, err := r.Entity.Pick(ctx, itemNames(candidates), utterance)
	if err != nil || !ok {
		return exact, candidates, err
	}
	for _, c := range candidates {
		if c.Name == picked {
			return c, nil, nil
		}
	}
	return exact, candidates, nil
}

func candidateNames(in []Customer) []string {
	out := make([]string, 0, len(in))
	for _, c := range in {
		out = append(out, c.Name)
	}
	return out
}

// ambiguousCustomerError turns a multi-candidate resolution into the exact
// question the model must ask the owner — never "not found", which sends the
// model asking for a name the owner already gave.
func ambiguousCustomerError(name string, cands []Customer) error {
	return fmt.Errorf("customer %q is ambiguous. Ask the owner which one they meant: %s? This is a choice question — do not add a yes/no tail.", name, strings.Join(candidateNames(cands), " or "))
}

func itemNames(in []Item) []string {
	out := make([]string, 0, len(in))
	for _, it := range in {
		out = append(out, it.Name)
	}
	return out
}

// Specs is the static tool catalogue. It is stable on purpose: prompt caching
// depends on this block not changing between turns.
func (r *Registry) Specs() []Spec {
	obj := func(props map[string]any, required ...string) map[string]any {
		// A nil slice marshals to JSON null, and Groq rejects that against the
		// 2020-12 metaschema. An empty schema must carry an empty array.
		if required == nil {
			required = []string{}
		}
		return map[string]any{
			"type":       "object",
			"properties": props,
			"required":   required,
		}
	}
	str := map[string]any{"type": "string"}
	num := map[string]any{"type": "number"}
	integer := map[string]any{"type": "integer"}

	return []Spec{
		{Name: "search_customers", Description: "Find customers by name or phone.", Parameters: obj(map[string]any{"query": str}, "query")},
		{Name: "get_item_details", Description: "Look up an item's unit, selling price and stock. Pass the product name only, e.g. biscuits.", Parameters: obj(map[string]any{"item": str}, "item")},
		{Name: "get_low_stock", Description: "List items at or below their low-stock threshold.", Parameters: obj(map[string]any{})},

		{Name: "start_bill", Description: "Open a bill draft for a customer, or a cash walk-in bill.", Parameters: obj(map[string]any{"customer": str, "walkin": map[string]any{"type": "boolean"}})},
		{Name: "set_bill_customer", Description: "Attach or change the customer on the open bill.", Parameters: obj(map[string]any{"customer": str}, "customer")},
		{Name: "add_bill_item", Description: "Add one item to the open bill. item is the product name only (e.g. biscuits); qty is a number; unit is the item's unit; rate_paise is the per-unit price in paise.", Parameters: obj(map[string]any{
			"item": str, "qty": num, "unit": str,
			"rate_paise": integer, "total_paise": integer,
			"mode":             map[string]any{"type": "string", "enum": []string{"rate", "total"}},
			"use_master_price": map[string]any{"type": "boolean"},
		}, "item", "qty", "mode")},
		{Name: "update_bill_line", Description: "Change the quantity or price of an existing line.", Parameters: obj(map[string]any{
			"item": str, "qty": num, "rate_paise": integer, "total_paise": integer,
		}, "item")},
		{Name: "finalize_bill", Description: "Freeze the draft and ask the owner to confirm.", Parameters: obj(map[string]any{"prompt": str}, "prompt")},
		{Name: "cancel_bill", Description: "Discard the open draft.", Parameters: obj(map[string]any{})},
		{Name: "bill_with_payment_draft", Description: "Create a bill and record a payment against it in one confirmation. items is an array; amount_paise is the money received.", Parameters: obj(map[string]any{
			"customer": str, "walkin": map[string]any{"type": "boolean"},
			"items": map[string]any{"type": "array", "items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"item": str, "qty": num, "unit": str,
					"rate_paise": integer, "total_paise": integer,
					"mode":             map[string]any{"type": "string", "enum": []string{"rate", "total"}},
					"use_master_price": map[string]any{"type": "boolean"},
				},
				"required": []string{"item", "qty", "mode"},
			}},
			"amount_paise": integer,
			"mode":         map[string]any{"type": "string", "enum": []string{"cash", "upi", "bank", "cheque", "card"}},
		}, "items", "amount_paise")},
		{Name: "record_payment_draft", Description: "Prepare a payment from a customer. amount_paise is the money received, in paise. Allocates oldest bills first.", Parameters: obj(map[string]any{
			"customer": str, "amount_paise": integer,
			"mode":         map[string]any{"type": "string", "enum": []string{"cash", "upi", "bank", "cheque", "card"}},
			"full_balance": map[string]any{"type": "boolean"},
		}, "customer")},
		{Name: "search_memory", Description: "Search remembered facts for this shop.", Parameters: obj(map[string]any{"query": str}, "query")},
		{Name: "forget_memory", Description: "Delete a remembered fact by id.", Parameters: obj(map[string]any{"memory_id": str}, "memory_id")},
		{Name: "save_memory", Description: "Remember a fact the owner taught. The exact words are read back for confirmation before anything is stored.", Parameters: obj(map[string]any{"fact": str, "category": str, "entity_ref": str}, "fact")},
		{Name: "get_customer_ledger", Description: "Read a customer's ledger entries.", Parameters: obj(map[string]any{"customer": str}, "customer")},
		{Name: "get_sales_summary", Description: "Sales for a period: total_paise is the billed amount, paid_paise what those bills received, udhaar_paise the remaining udhaar, received_paise the money actually collected in the period (any mode). Use received_paise for cash-received questions.", Parameters: obj(map[string]any{"period": map[string]any{"type": "string", "enum": []string{"today", "week", "month", "year"}}})},
		{Name: "get_pending_receivables", Description: "Customers who owe money, largest first.", Parameters: obj(map[string]any{"limit": integer})},
		{Name: "get_top_customers", Description: "Top customers by outstanding balance.", Parameters: obj(map[string]any{"limit": integer})},
		{Name: "get_invoice", Description: "Find one bill by its number.", Parameters: obj(map[string]any{"number": str}, "number")},
		{Name: "create_note", Description: "Save a plain note on a customer. No confirmation is needed; it has no money or stock effect.", Parameters: obj(map[string]any{"customer": str, "body": str}, "customer", "body")},
		{Name: "create_customer_draft", Description: "Prepare a new customer. name is required; phone and address are optional.", Parameters: obj(map[string]any{"name": str, "phone": str, "address": str}, "name")},
		{Name: "update_customer_draft", Description: "Prepare a correction to an existing customer. Only pass the fields the owner wants to change: name, phone, address, gstin or state_code.", Parameters: obj(map[string]any{"customer": str, "name": str, "phone": str, "address": str, "gstin": str, "state_code": str}, "customer")},
		{Name: "update_item_draft", Description: "Prepare a correction to an existing stock item. Only pass the fields the owner wants to change: name, unit, sell_price_paise, cost_price_paise, gst_rate_bp, low_stock_threshold or aliases.", Parameters: obj(map[string]any{"item": str, "name": str, "unit": str, "sell_price_paise": integer, "cost_price_paise": integer, "gst_rate_bp": integer, "low_stock_threshold": num, "aliases": map[string]any{"type": "array", "items": str}}, "item")},
		{Name: "undo_last", Description: "Undo the last bill or payment within 30 seconds. Opens the same destructive confirmation as a void.", Parameters: obj(map[string]any{})},
		{Name: "add_stock_draft", Description: "Add stock for an existing item, or create a new item when the product does not exist yet. qty is the quantity received; unit defaults to the item's unit (or piece for a new item).", Parameters: obj(map[string]any{
			"item": str, "qty": num, "unit": str, "rate_paise": integer,
			"opening": map[string]any{"type": "boolean"},
		}, "item", "qty")},
		{Name: "delete_customer_draft", Description: "Prepare to delete a customer. Refused if they have bills or payments. Requires explicit confirmation.", Parameters: obj(map[string]any{"customer": str}, "customer")},
		{Name: "delete_item_draft", Description: "Prepare to delete a stock item. Refused if it has bills or sales. Requires explicit confirmation.", Parameters: obj(map[string]any{"item": str}, "item")},
		{Name: "void_payment_draft", Description: "Prepare to void a saved payment. Requires an explicit confirmation naming the customer and amount.", Parameters: obj(map[string]any{"customer": str, "amount_paise": integer}, "customer")},
		{Name: "void_bill_draft", Description: "Prepare to void a saved unpaid bill. Requires an explicit confirmation naming the bill.", Parameters: obj(map[string]any{"customer": str, "number": str})},
	}
}

// SpecsFor picks the small mode-specific subset the routed turn may use. It is
// deliberately narrower than the domain: a bill-create turn cannot see payment
// or delete tools, so a confused model has no cross-domain action available.
func (r *Registry) SpecsFor(domain, mode, directRead string) []Spec {
	names := map[string]bool{}
	add := func(ns ...string) {
		for _, n := range ns {
			names[n] = true
		}
	}
	switch mode {
	case "bill_create":
		add("start_bill", "add_bill_item", "finalize_bill", "get_item_details")
	case "bill_modify":
		add("update_bill_line", "finalize_bill", "get_item_details")
	case "payment_record":
		add("record_payment_draft", "get_customer_ledger", "search_customers")
	case "stock_add":
		add("add_stock_draft", "get_item_details")
	case "customer_create":
		add("create_customer_draft", "search_customers")
	case "note_create":
		add("create_note", "search_customers")
	case "read_query":
		switch directRead {
		case "needs_entity_arg":
			add("get_customer_ledger", "get_item_details", "get_invoice")
		case "", "none":
			add("get_sales_summary", "get_pending_receivables", "get_low_stock", "get_top_customers")
		default:
			add(directRead)
		}
	case "destructive_void_delete":
		switch domain {
		case "billing":
			add("void_bill_draft", "get_invoice")
		case "payments":
			add("void_payment_draft", "get_customer_ledger")
		default:
			add("delete_customer_draft", "delete_item_draft")
		}
	case "memory_ops":
		add("search_memory", "save_memory", "forget_memory")
	default:
		return r.SpecsForDomain(domain)
	}

	all := r.Specs()
	out := make([]Spec, 0, len(names))
	for _, spec := range all {
		if names[spec.Name] {
			out = append(out, spec)
		}
	}
	return out
}

// SpecsForDomain returns only the tool schemas a routed turn is allowed to see.
// Keeping the subset small reduces tokens and makes cross-domain hallucinations
// impossible; an unknown/empty domain keeps the full registry for fallback.
func (r *Registry) SpecsForDomain(domain string) []Spec {
	names := map[string]bool{}
	switch domain {
	case "billing":
		for _, n := range []string{"start_bill", "add_bill_item", "update_bill_line", "finalize_bill", "void_bill_draft", "undo_last"} {
			names[n] = true
		}
	case "payments":
		for _, n := range []string{"record_payment_draft", "bill_with_payment_draft", "void_payment_draft", "get_customer_ledger", "undo_last"} {
			names[n] = true
		}
	case "stock_and_customers":
		for _, n := range []string{"add_stock_draft", "create_customer_draft", "update_customer_draft", "update_item_draft", "create_note", "delete_customer_draft", "delete_item_draft"} {
			names[n] = true
		}
	case "analytics_reads":
		for _, n := range []string{
			"get_sales_summary", "get_pending_receivables", "get_low_stock", "get_top_customers",
			"get_customer_ledger", "get_item_details", "get_invoice",
		} {
			names[n] = true
		}
	case "memory_ops":
		for _, n := range []string{"search_memory", "save_memory", "forget_memory"} {
			names[n] = true
		}
	case "none_chat":
		return nil
	default:
		return r.Specs()
	}

	all := r.Specs()
	out := make([]Spec, 0, len(names))
	for _, spec := range all {
		if names[spec.Name] {
			out = append(out, spec)
		}
	}
	return out
}

// IsWrite reports whether a tool mutates the draft. The brain uses it to decide
// whether a reply must mention the draft.
func IsWrite(name string) bool {
	switch name {
	case "start_bill", "set_bill_customer", "add_bill_item", "update_bill_line", "finalize_bill", "cancel_bill":
		return true
	}
	return false
}

// Call executes one tool call. Writes go through the turn so they are covered by
// the same CAS and rollback rules as everything else.
func (r *Registry) Call(ctx context.Context, turn *voice.Turn, st voice.State, name string, raw json.RawMessage, transcript string) (string, error) {
	switch name {
	case "search_customers":
		var a struct {
			Query string `json:"query"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		_, cands, err := r.CRM.FindCustomer(ctx, turn.BusinessID(), a.Query)
		if err != nil {
			return "", err
		}
		return jsonString(map[string]any{"candidates": cands}), nil

	case "get_item_details":
		var a struct {
			Item string `json:"item"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		item, cands, err := r.resolveItem(ctx, turn.BusinessID(), a.Item, transcript)
		if err != nil {
			return "", err
		}
		if item.Name == "" {
			return jsonString(map[string]any{"found": false, "candidates": cands}), nil
		}
		return jsonString(map[string]any{"found": true, "item": item}), nil

	case "get_low_stock":
		items, err := r.CRM.LowStock(ctx, turn.BusinessID())
		if err != nil {
			return "", err
		}
		return jsonString(map[string]any{"items": items}), nil

	case "start_bill":
		var a startBillArgs
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		var customer Customer
		if a.Customer != "" && !a.Walkin {
			c, cands, err := r.resolveCustomer(ctx, turn, a.Customer, transcript)
			if err != nil {
				return "", err
			}
			if c.ID == "" {
				if len(cands) > 0 {
					return "", ambiguousCustomerError(a.Customer, cands)
				}
				return "", fmt.Errorf("customer %q not found", a.Customer)
			}
			customer = c
		}
		return r.mutate(turn, transcript, func(st *voice.State) error {
			st.Draft = voice.Draft{Kind: "bill", Walkin: a.Walkin}
			if customer.ID != "" {
				st.Draft.CustomerID = customer.ID
				st.Draft.CustomerName = customer.Name
			}
			return nil
		})

	case "set_bill_customer":
		var a setCustomerArgs
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		c, cands, err := r.resolveCustomer(ctx, turn, a.Customer, transcript)
		if err != nil {
			return "", err
		}
		if c.ID == "" {
			if len(cands) > 0 {
				return "", ambiguousCustomerError(a.Customer, cands)
			}
			return "", fmt.Errorf("customer %q not found", a.Customer)
		}
		return r.mutate(turn, transcript, func(st *voice.State) error {
			if st.Draft.Kind == "" {
				st.Draft.Kind = "bill"
			}
			st.Draft.CustomerID = c.ID
			st.Draft.CustomerName = c.Name
			st.Draft.Walkin = false
			return nil
		})

	case "add_bill_item":
		var a addItemArgs
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		item, cands, err := r.resolveItem(ctx, turn.BusinessID(), a.Item, transcript)
		if err != nil {
			return "", err
		}
		if item.ID == "" {
			return "", fmt.Errorf("item %q not found; candidates: %s", a.Item, names(cands))
		}
		unit := a.Unit
		if unit == "" {
			unit = item.Unit
		}
		mode := a.Mode
		if mode == "" {
			mode = "rate"
		}
		rate, total := a.Rate, a.Total
		if mode == "rate" && rate == 0 {
			if !a.UsePrice && item.SellingPaise > 0 {
				// The model may propose the master price, but only as explicitly
				// requested; the verifier still requires the owner to accept it.
				rate = item.SellingPaise
			}
		}
		return r.mutate(turn, transcript, func(st *voice.State) error {
			if st.Draft.Kind == "" {
				st.Draft.Kind = "bill"
			}
			st.Draft.Lines = append(st.Draft.Lines, voice.DraftLine{
				ItemID: item.ID, ItemName: item.Name,
				Qty: strconv.FormatFloat(a.Qty, 'f', -1, 64), Unit: unit,
				AmountMode: mode, RatePaise: rate, TotalPaise: total,
			})
			return nil
		})

	case "update_bill_line":
		var a updateLineArgs
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		return r.mutate(turn, transcript, func(st *voice.State) error {
			for i := range st.Draft.Lines {
				if !strings.EqualFold(st.Draft.Lines[i].ItemName, a.Item) {
					continue
				}
				if a.Qty != nil {
					st.Draft.Lines[i].Qty = strconv.FormatFloat(*a.Qty, 'f', -1, 64)
				}
				if a.Rate != nil {
					st.Draft.Lines[i].AmountMode = "rate"
					st.Draft.Lines[i].RatePaise = *a.Rate
					st.Draft.Lines[i].TotalPaise = 0
				}
				if a.Total != nil {
					st.Draft.Lines[i].AmountMode = "total"
					st.Draft.Lines[i].TotalPaise = *a.Total
					st.Draft.Lines[i].RatePaise = 0
				}
				return nil
			}
			return fmt.Errorf("no line for %q", a.Item)
		})

	case "finalize_bill":
		var a finalizeArgs
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		return r.mutate(turn, transcript, func(st *voice.State) error {
			if st.Draft.Kind == "" || len(st.Draft.Lines) == 0 {
				return fmt.Errorf("there is nothing to confirm yet")
			}
			// Go opens the gate. The model asked; the state machine decides.
			// Punctuation does not survive TTS, so the prompt must end with an
			// explicit instruction instead of relying on question intonation.
			prompt := strings.TrimSpace(a.Prompt)
			if prompt == "" {
				prompt = "Confirm this bill?"
			}
			if !strings.Contains(prompt, "Say yes or no") {
				prompt += " Say yes or no."
			}
			st.Pending = &voice.Pending{
				Kind:       "bill.commit",
				ProposalID: proposalID(turn, "prop"),
				Prompt:     prompt,
				OpenedSeq:  turn.Seq(),
			}
			return nil
		})

	case "bill_with_payment_draft":
		var a struct {
			Customer    string        `json:"customer"`
			Walkin      bool          `json:"walkin"`
			Items       []addItemArgs `json:"items"`
			AmountPaise int64         `json:"amount_paise"`
			Mode        string        `json:"mode"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		if len(a.Items) == 0 {
			return "", fmt.Errorf("the bill has no items")
		}
		if a.AmountPaise <= 0 {
			return "", fmt.Errorf("how much was received?")
		}
		var cust Customer
		if a.Customer != "" && !a.Walkin {
			c, cands, err := r.resolveCustomer(ctx, turn, a.Customer, transcript)
			if err != nil {
				return "", err
			}
			if c.ID == "" {
				if len(cands) > 0 {
					return "", ambiguousCustomerError(a.Customer, cands)
				}
				if len(cands) > 0 {
					return "", ambiguousCustomerError(a.Customer, cands)
				}
				return "", fmt.Errorf("customer %q not found", a.Customer)
			}
			cust = c
		}

		lines := make([]voice.DraftLine, 0, len(a.Items))
		for _, it := range a.Items {
			item, cands, err := r.resolveItem(ctx, turn.BusinessID(), it.Item, transcript)
			if err != nil {
				return "", err
			}
			if item.ID == "" {
				return "", fmt.Errorf("item %q not found; %d candidate(s)", it.Item, len(cands))
			}
			unit := it.Unit
			if unit == "" {
				unit = item.Unit
			}
			mode := it.Mode
			if mode == "" {
				mode = "rate"
			}
			rate := it.Rate
			if mode == "rate" && rate == 0 && item.SellingPaise > 0 {
				rate = item.SellingPaise
			}
			lines = append(lines, voice.DraftLine{
				ItemID: item.ID, ItemName: item.Name,
				Qty: strconv.FormatFloat(it.Qty, 'f', -1, 64), Unit: unit,
				AmountMode: mode, RatePaise: rate, TotalPaise: it.Total,
			})
		}

		mode := a.Mode
		if mode == "" {
			mode = "cash"
		}
		name := cust.Name
		if a.Walkin || name == "" {
			name = "Cash"
		}

		return r.mutate(turn, transcript, func(st *voice.State) error {
			st.Draft = voice.Draft{
				Kind: "bill+payment", CustomerID: cust.ID, CustomerName: cust.Name,
				Walkin: a.Walkin, Lines: lines,
				PaymentPaise: a.AmountPaise, PaymentMode: mode,
				PaymentKey: paymentKey(turn, "voice-combo", cust.ID),
			}
			st.Pending = &voice.Pending{
				Kind:       "bill.pay.commit",
				ProposalID: st.Draft.PaymentKey,
				Prompt:     fmt.Sprintf("Make %s's bill and take %d rupees? Say yes or no.", name, a.AmountPaise/100),
				OpenedSeq:  turn.Seq(),
			}
			return nil
		})

	case "record_payment_draft":
		var a struct {
			Customer    string `json:"customer"`
			AmountPaise int64  `json:"amount_paise"`
			Mode        string `json:"mode"`
			FullBalance bool   `json:"full_balance"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		cust, cands, err := r.resolveCustomer(ctx, turn, a.Customer, transcript)
		if err != nil {
			return "", err
		}
		if cust.ID == "" {
			if len(cands) > 0 {
				return "", ambiguousCustomerError(a.Customer, cands)
			}
			return "", fmt.Errorf("customer %q not found", a.Customer)
		}
		invoices, err := r.CRM.OutstandingInvoices(ctx, turn.BusinessID(), cust.ID)
		if err != nil {
			return "", err
		}

		amount := a.AmountPaise
		if a.FullBalance || amount == 0 {
			amount = 0
			for _, inv := range invoices {
				if due := inv.ReceivablePaise - inv.PaidPaise; due > 0 {
					amount += due
				}
			}
			if amount == 0 {
				amount = cust.BalancePaise
			}
		}
		if amount <= 0 {
			return "", fmt.Errorf("how much was received?")
		}

		plan := payments.Allocate(amount, cust.BalancePaise, toAllocatorInvoices(invoices))
		mode := a.Mode
		if mode == "" {
			mode = "cash"
		}

		return r.mutate(turn, transcript, func(st *voice.State) error {
			draft := voice.Draft{
				Kind: "payment", CustomerID: cust.ID, CustomerName: cust.Name,
				PaymentPaise: amount, PaymentMode: mode,
				AdvancePaise: plan.Advance, UninvoicedPaise: plan.Uninvoiced,
				PaymentKey: paymentKey(turn, "voice-pay", cust.ID),
			}
			for _, al := range plan.Allocations {
				draft.PaymentAllocations = append(draft.PaymentAllocations, voice.DraftPaymentAllocation{
					InvoiceID: al.InvoiceID, Number: al.Number,
					AmountPaise: al.AmountPaise, PaidBefore: al.PaidBefore, Receivable: al.Receivable,
				})
			}
			st.Draft = draft
			// A single-step financial write opens its gate immediately.
			st.Pending = &voice.Pending{
				Kind:       "payment.commit",
				ProposalID: draft.PaymentKey,
				TargetID:   draft.PaymentKey,
				Prompt:     fmt.Sprintf("Take %d rupees from %s? Say yes or no.", amount/100, cust.Name),
				OpenedSeq:  turn.Seq(),
			}
			return nil
		})

	case "search_memory":
		var a struct {
			Query string `json:"query"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		if r.Memory == nil {
			return jsonString(map[string]any{"facts": []any{}}), nil
		}
		facts := r.Memory.Retrieve(ctx, turn.BusinessID(), a.Query, 5)
		return jsonString(map[string]any{"facts": facts}), nil

	case "forget_memory":
		var a struct {
			ID string `json:"memory_id"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		if r.Memory == nil {
			return "", fmt.Errorf("memory is not available")
		}
		if err := r.Memory.Forget(ctx, turn.BusinessID(), a.ID); err != nil {
			return "", err
		}
		return jsonString(map[string]any{"ok": true}), nil

	case "save_memory":
		var a struct {
			Fact      string `json:"fact"`
			Category  string `json:"category"`
			EntityRef string `json:"entity_ref"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		fact := strings.TrimSpace(a.Fact)
		if fact == "" {
			return "", fmt.Errorf("what should I remember?")
		}
		return r.mutate(turn, transcript, func(st *voice.State) error {
			st.Draft = voice.Draft{
				Kind: "memory", MemoryFact: fact,
				MemoryCategory: strings.TrimSpace(a.Category), MemoryEntityRef: strings.TrimSpace(a.EntityRef),
			}
			st.Pending = &voice.Pending{
				Kind: "memory.save", ProposalID: proposalID(turn, "mem"),
				Prompt:    fmt.Sprintf("Remember this: %q? Say yes or no.", fact),
				OpenedSeq: turn.Seq(),
			}
			return nil
		})

	case "get_customer_ledger":
		var a struct {
			Customer string `json:"customer"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		cust, cands, err := r.resolveCustomer(ctx, turn, a.Customer, transcript)
		if err != nil {
			return "", err
		}
		if cust.ID == "" {
			if len(cands) > 0 {
				return "", ambiguousCustomerError(a.Customer, cands)
			}
			return "", fmt.Errorf("customer %q not found", a.Customer)
		}
		rows, err := r.CRM.CustomerLedger(ctx, turn.BusinessID(), cust.ID)
		if err != nil {
			return "", err
		}
		return jsonString(map[string]any{"customer": cust.Name, "balance_paise": cust.BalancePaise, "entries": rows}), nil

	case "get_sales_summary":
		var a struct {
			Period string `json:"period"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		from, to := periodRange(a.Period, time.Now())
		res, err := r.CRM.SalesInRange(ctx, turn.BusinessID(), from, to)
		if err != nil {
			return "", err
		}
		return jsonString(map[string]any{
			"period":         a.Period,
			"total_paise":    res.TotalPaise,
			"bills":          res.Count,
			"paid_paise":     res.PaidPaise,
			"udhaar_paise":   res.UdhaarPaise,
			"received_paise": res.ReceivedPaise,
		}), nil

	case "get_pending_receivables":
		var a struct {
			Limit int `json:"limit"`
		}
		_ = json.Unmarshal(raw, &a)
		if a.Limit <= 0 {
			a.Limit = 10
		}
		dues, total, err := r.CRM.PendingReceivables(ctx, turn.BusinessID(), a.Limit)
		if err != nil {
			return "", err
		}
		return jsonString(map[string]any{"total_due_paise": total, "customers": dues}), nil

	case "get_top_customers":
		var a struct {
			Limit int `json:"limit"`
		}
		_ = json.Unmarshal(raw, &a)
		if a.Limit <= 0 {
			a.Limit = 5
		}
		dues, err := r.CRM.TopCustomers(ctx, turn.BusinessID(), a.Limit, "outstanding")
		if err != nil {
			return "", err
		}
		return jsonString(map[string]any{"customers": dues}), nil

	case "get_invoice":
		var a struct {
			Number string `json:"number"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		inv, found, err := r.CRM.InvoiceByNumber(ctx, turn.BusinessID(), a.Number)
		if err != nil {
			return "", err
		}
		if !found {
			return jsonString(map[string]any{"found": false}), nil
		}
		return jsonString(map[string]any{"found": true, "invoice": inv}), nil

	case "create_note":
		var a struct {
			Customer string `json:"customer"`
			Body     string `json:"body"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		body := strings.TrimSpace(a.Body)
		if body == "" {
			return "", fmt.Errorf("the note is empty")
		}
		cust, cands, err := r.resolveCustomer(ctx, turn, a.Customer, transcript)
		if err != nil {
			return "", err
		}
		if cust.ID == "" {
			if len(cands) > 0 {
				return "", ambiguousCustomerError(a.Customer, cands)
			}
			return "", fmt.Errorf("customer %q not found", a.Customer)
		}
		return r.mutate(turn, transcript, func(st *voice.State) error {
			// No Pending: a note is the deliberate low-risk exception.
			st.Draft = voice.Draft{Kind: "note", CustomerID: cust.ID, CustomerName: cust.Name, Note: body}
			return nil
		})

	case "create_customer_draft":
		var a struct {
			Name    string `json:"name"`
			Phone   string `json:"phone"`
			Address string `json:"address"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		name := strings.TrimSpace(a.Name)
		if name == "" {
			return "", fmt.Errorf("what is the customer's name?")
		}
		if err := latinName("customer", name); err != nil {
			return "", err
		}
		// Refuse a second record for a name that already resolves exactly.
		if existing, _, err := r.CRM.FindCustomer(ctx, turn.BusinessID(), name); err == nil && existing.ID != "" {
			return "", fmt.Errorf("%s already exists", existing.Name)
		}
		return r.mutate(turn, transcript, func(st *voice.State) error {
			st.Draft = voice.Draft{
				Kind: "customer", CustomerName: name,
				NewCustomerPhone: a.Phone, NewCustomerAddress: a.Address,
			}
			st.Pending = &voice.Pending{
				Kind: "customer.commit", ProposalID: proposalID(turn, "cust"),
				Prompt:    fmt.Sprintf("Add %s as a new customer? Say yes or no.", name),
				OpenedSeq: turn.Seq(),
			}
			return nil
		})

	case "update_customer_draft":
		var a struct {
			Customer  string `json:"customer"`
			Name      string `json:"name"`
			Phone     string `json:"phone"`
			Address   string `json:"address"`
			GSTIN     string `json:"gstin"`
			StateCode string `json:"state_code"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		cust, cands, err := r.resolveCustomer(ctx, turn, a.Customer, transcript)
		if err != nil {
			return "", err
		}
		if cust.ID == "" {
			if len(cands) > 0 {
				return "", ambiguousCustomerError(a.Customer, cands)
			}
			return "", fmt.Errorf("customer %q not found", a.Customer)
		}
		name, phone := strings.TrimSpace(a.Name), strings.TrimSpace(a.Phone)
		address, gstin, stateCode := strings.TrimSpace(a.Address), strings.TrimSpace(a.GSTIN), strings.TrimSpace(a.StateCode)
		if name == "" && phone == "" && address == "" && gstin == "" && stateCode == "" {
			return "", fmt.Errorf("what should I change for %s?", cust.Name)
		}
		if phone != "" {
			if _, err := validate.Phone(phone); err != nil {
				return "", err
			}
		}
		if gstin != "" {
			if _, err := validate.GSTIN(gstin); err != nil {
				return "", err
			}
		}
		if stateCode != "" {
			if _, err := validate.StateCode(stateCode); err != nil {
				return "", err
			}
		}
		parts := []string{cust.Name}
		if name != "" {
			parts = append(parts, "name: "+name)
		}
		if phone != "" {
			parts = append(parts, "phone: "+phone)
		}
		if address != "" {
			parts = append(parts, "address: "+address)
		}
		if gstin != "" {
			parts = append(parts, "GSTIN: "+gstin)
		}
		if stateCode != "" {
			parts = append(parts, "state code: "+stateCode)
		}
		return r.mutate(turn, transcript, func(st *voice.State) error {
			st.Draft = voice.Draft{
				Kind: "customer", CustomerID: cust.ID, CustomerName: cust.Name,
				UpdateCustomerID:        cust.ID,
				UpdateCustomerName:      name,
				UpdateCustomerPhone:     phone,
				UpdateCustomerAddress:   address,
				UpdateCustomerGSTIN:     gstin,
				UpdateCustomerStateCode: stateCode,
			}
			st.Pending = &voice.Pending{
				Kind:       "customer.update",
				ProposalID: proposalID(turn, "cust-upd"),
				Prompt:     strings.Join(parts, " · ") + " — update this? Say yes or no.",
				OpenedSeq:  turn.Seq(),
			}
			return nil
		})

	case "update_item_draft":
		var a struct {
			Item              string   `json:"item"`
			Name              string   `json:"name"`
			Unit              string   `json:"unit"`
			SellPricePaise    *int64   `json:"sell_price_paise"`
			CostPricePaise    *int64   `json:"cost_price_paise"`
			GSTRateBP         *int     `json:"gst_rate_bp"`
			LowStockThreshold *float64 `json:"low_stock_threshold"`
			Aliases           []string `json:"aliases"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		item, cands, err := r.resolveItem(ctx, turn.BusinessID(), a.Item, transcript)
		if err != nil {
			return "", err
		}
		if item.ID == "" {
			return "", fmt.Errorf("item %q not found; %d candidate(s)", a.Item, len(cands))
		}
		name, unit := strings.TrimSpace(a.Name), strings.TrimSpace(a.Unit)
		if name == "" && unit == "" && a.SellPricePaise == nil && a.CostPricePaise == nil &&
			a.GSTRateBP == nil && a.LowStockThreshold == nil && len(a.Aliases) == 0 {
			return "", fmt.Errorf("what should I change for %s?", item.Name)
		}
		if a.GSTRateBP != nil && !billing.ValidRate(*a.GSTRateBP) {
			return "", fmt.Errorf("GST rate must be 0, 5, 12, 18 or 28 percent")
		}
		parts := []string{item.Name}
		if name != "" {
			parts = append(parts, "name: "+name)
		}
		if unit != "" {
			parts = append(parts, "unit: "+unit)
		}
		if a.SellPricePaise != nil {
			parts = append(parts, fmt.Sprintf("rate: %.2f rupees", float64(*a.SellPricePaise)/100))
		}
		if a.CostPricePaise != nil {
			parts = append(parts, fmt.Sprintf("cost: %.2f rupees", float64(*a.CostPricePaise)/100))
		}
		if a.GSTRateBP != nil {
			parts = append(parts, fmt.Sprintf("GST: %.2f%%", float64(*a.GSTRateBP)/100))
		}
		if a.LowStockThreshold != nil {
			parts = append(parts, fmt.Sprintf("low stock: %.2f", *a.LowStockThreshold))
		}
		if len(a.Aliases) > 0 {
			parts = append(parts, "aliases: "+strings.Join(a.Aliases, ", "))
		}
		return r.mutate(turn, transcript, func(st *voice.State) error {
			st.Draft = voice.Draft{
				Kind: "stock", StockItemID: item.ID, StockItemName: item.Name,
				UpdateItemID:            item.ID,
				UpdateItemName:          name,
				UpdateItemUnit:          unit,
				UpdateSellPricePaise:    a.SellPricePaise,
				UpdateCostPricePaise:    a.CostPricePaise,
				UpdateGSTRateBP:         a.GSTRateBP,
				UpdateLowStockThreshold: a.LowStockThreshold,
				UpdateItemAliases:       a.Aliases,
			}
			st.Pending = &voice.Pending{
				Kind:       "item.update",
				ProposalID: proposalID(turn, "item-upd"),
				Prompt:     strings.Join(parts, " · ") + " — update this? Say yes or no.",
				OpenedSeq:  turn.Seq(),
			}
			return nil
		})

	case "add_stock_draft":
		var a struct {
			Item      string  `json:"item"`
			Qty       float64 `json:"qty"`
			Unit      string  `json:"unit"`
			RatePaise int64   `json:"rate_paise"`
			Opening   bool    `json:"opening"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		if a.Qty <= 0 {
			return "", fmt.Errorf("how much stock arrived?")
		}
		name := strings.TrimSpace(a.Item)
		item, cands, err := r.resolveItem(ctx, turn.BusinessID(), a.Item, transcript)
		if err != nil {
			return "", err
		}
		unit := strings.TrimSpace(a.Unit)

		// Existing item: a restock, exactly as before.
		if item.ID != "" {
			if unit == "" {
				unit = item.Unit
			}
			return r.mutate(turn, transcript, func(st *voice.State) error {
				st.Draft = voice.Draft{
					Kind:          "stock",
					StockItemID:   item.ID,
					StockItemName: item.Name,
					StockQty:      a.Qty, StockUnit: unit,
					StockRatePaise: a.RatePaise, StockOpening: a.Opening,
				}
				st.Pending = &voice.Pending{
					Kind: "stock.commit", ProposalID: proposalID(turn, "stock"),
					Prompt:    fmt.Sprintf("Add %.0f %s to %s? Say yes or no.", a.Qty, unit, item.Name),
					OpenedSeq: turn.Seq(),
				}
				return nil
			})
		}

		// Ambiguous spelling must be resolved, never guessed into a new item.
		if len(cands) > 0 {
			return "", fmt.Errorf("item %q is ambiguous; candidates: %s", name, names(cands))
		}
		if name == "" {
			return "", fmt.Errorf("which item arrived?")
		}
		if err := latinName("item", name); err != nil {
			return "", err
		}
		if unit == "" {
			unit = "piece"
		}
		return r.mutate(turn, transcript, func(st *voice.State) error {
			st.Draft = voice.Draft{
				Kind:          "stock",
				StockItemName: name,
				StockQty:      a.Qty, StockUnit: unit,
				StockRatePaise: a.RatePaise, StockOpening: a.Opening,
			}
			st.Pending = &voice.Pending{
				Kind: "stock.commit", ProposalID: proposalID(turn, "stock"),
				Prompt:    fmt.Sprintf("Create new item %s with %.0f %s? Say yes or no.", name, a.Qty, unit),
				OpenedSeq: turn.Seq(),
			}
			return nil
		})

	case "delete_customer_draft":
		var a struct {
			Customer string `json:"customer"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		cust, cands, err := r.resolveCustomer(ctx, turn, a.Customer, transcript)
		if err != nil {
			return "", err
		}
		if cust.ID == "" {
			if len(cands) > 0 {
				return "", ambiguousCustomerError(a.Customer, cands)
			}
			return "", fmt.Errorf("customer %q not found", a.Customer)
		}
		return r.mutate(turn, transcript, func(st *voice.State) error {
			st.Pending = &voice.Pending{
				Kind: "customer.delete", ProposalID: proposalID(turn, "del-cust"),
				TargetID: cust.ID, Destructive: true,
				Prompt:    fmt.Sprintf("Delete %s? Say yes or no.", cust.Name),
				OpenedSeq: turn.Seq(),
			}
			return nil
		})

	case "delete_item_draft":
		var a struct {
			Item string `json:"item"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		item, cands, err := r.resolveItem(ctx, turn.BusinessID(), a.Item, transcript)
		if err != nil {
			return "", err
		}
		if item.ID == "" {
			return "", fmt.Errorf("item %q not found; %d candidate(s)", a.Item, len(cands))
		}
		return r.mutate(turn, transcript, func(st *voice.State) error {
			st.Pending = &voice.Pending{
				Kind: "item.delete", ProposalID: proposalID(turn, "del-item"),
				TargetID: item.ID, Destructive: true,
				Prompt:    fmt.Sprintf("Delete %s? Say yes or no.", item.Name),
				OpenedSeq: turn.Seq(),
			}
			return nil
		})

	case "undo_last":
		c := st.Committed
		if c == nil || c.LastAt.IsZero() || time.Since(c.LastAt) > 30*time.Second {
			return "", fmt.Errorf("kuch undo karne ko nahi hai")
		}
		var p voice.Pending
		switch c.LastKind {
		case "bill":
			p = voice.Pending{
				Kind: "invoice.void", ProposalID: proposalID(turn, "undo"),
				TargetID:    c.LastID,
				Prompt:      fmt.Sprintf("Undo %s's bill %s? Say yes or no.", c.LastCustomerName, c.LastNumber),
				Destructive: true, OpenedSeq: turn.Seq(),
			}
		case "payment":
			p = voice.Pending{
				Kind: "payment.void", ProposalID: proposalID(turn, "undo"),
				TargetID:    c.LastID,
				Prompt:      fmt.Sprintf("Void %s's payment of %d rupees? Say yes or no.", c.LastCustomerName, c.LastAmountPaise/100),
				Destructive: true, OpenedSeq: turn.Seq(),
			}
		default:
			return "", fmt.Errorf("yeh action undo nahi ho sakta")
		}
		if p.TargetID == "" {
			return "", fmt.Errorf("yeh action undo nahi ho sakta")
		}
		return r.mutate(turn, transcript, func(st *voice.State) error {
			st.Pending = &p
			return nil
		})

	case "void_payment_draft":
		var a struct {
			Customer    string `json:"customer"`
			AmountPaise int64  `json:"amount_paise"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		cust, cands, err := r.resolveCustomer(ctx, turn, a.Customer, transcript)
		if err != nil {
			return "", err
		}
		if cust.ID == "" {
			if len(cands) > 0 {
				return "", ambiguousCustomerError(a.Customer, cands)
			}
			return "", fmt.Errorf("customer %q not found", a.Customer)
		}
		pay, others, err := r.CRM.FindPayment(ctx, turn.BusinessID(), cust.ID, a.AmountPaise)
		if err != nil {
			return "", err
		}
		if pay.ID == "" {
			if len(others) > 1 {
				return "", fmt.Errorf("%s has %d matching payments; say the amount", cust.Name, len(others))
			}
			return "", fmt.Errorf("no matching payment for %s", cust.Name)
		}
		return r.mutate(turn, transcript, func(st *voice.State) error {
			st.Pending = &voice.Pending{
				Kind:        "payment.void",
				ProposalID:  proposalID(turn, "void-pay"),
				TargetID:    pay.ID,
				Prompt:      fmt.Sprintf("Void %s's payment of %d rupees? Say yes or no.", cust.Name, pay.AmountPaise/100),
				Destructive: true,
				OpenedSeq:   turn.Seq(),
			}
			return nil
		})

	case "void_bill_draft":
		var a struct {
			Customer string `json:"customer"`
			Number   string `json:"number"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		inv, cands, err := r.CRM.FindInvoice(ctx, turn.BusinessID(), a.Number, a.Customer)
		if err != nil {
			return "", err
		}
		if inv.ID == "" {
			return "", fmt.Errorf("no active bill matched; candidates: %d", len(cands))
		}
		if inv.Status == "void" {
			return "", fmt.Errorf("bill %s is already void", inv.Number)
		}
		if inv.PaidPaise != 0 {
			return "", fmt.Errorf("bill %s has a payment against it; void the payment first", inv.Number)
		}
		return r.mutate(turn, transcript, func(st *voice.State) error {
			st.Pending = &voice.Pending{
				Kind:        "invoice.void",
				ProposalID:  proposalID(turn, "void"),
				TargetID:    inv.ID,
				Prompt:      fmt.Sprintf("Void %s's bill %s? Say yes or no.", inv.CustomerName, inv.Number),
				Destructive: true,
				OpenedSeq:   turn.Seq(),
			}
			return nil
		})

	case "cancel_bill":
		return r.mutate(turn, transcript, func(st *voice.State) error {
			st.Draft = voice.Draft{}
			st.Pending = nil
			return nil
		})
	}

	return "", fmt.Errorf("unknown tool %q", name)
}

func (r *Registry) mutate(turn *voice.Turn, transcript string, fn func(*voice.State) error) (string, error) {
	if turn == nil {
		return "", fmt.Errorf("no active turn")
	}
	if err := r.Manager.Apply(turn, func(st *voice.State) error {
		if err := fn(st); err != nil {
			return err
		}
		if t := strings.TrimSpace(transcript); t != "" {
			if st.Draft.Said == "" {
				st.Draft.Said = t
			} else if !strings.Contains(st.Draft.Said, t) {
				st.Draft.Said = strings.TrimSpace(st.Draft.Said + " " + t)
			}
			if len(st.Draft.Said) > 2000 {
				st.Draft.Said = st.Draft.Said[len(st.Draft.Said)-2000:]
			}
		}
		return nil
	}); err != nil {
		return "", err
	}
	st, err := r.Manager.Resume(context.Background(), turn.SessionID())
	if err != nil {
		return "", err
	}
	payload := map[string]any{
		"draft":       st.Draft.Summary(),
		"lines":       st.Draft.LinesSummary(),
		"total_ready": len(st.Draft.Lines) > 0,
	}
	if st.Pending != nil {
		// A confirmation gate is open: the write has NOT happened. A bare
		// "ok": true is what made the model narrate "customer created" while
		// the gate sat unconfirmed and nothing reached the database.
		payload["gate"] = true
		payload["drafted"] = true
		payload["awaiting_confirmation"] = true
		payload["gate_prompt"] = st.Pending.Prompt
		payload["saved"] = false
	} else {
		payload["ok"] = true
		payload["gate"] = false
	}
	return jsonString(payload), nil
}

// proposalID and paymentKey include the session id and the turn seq. The seq
// restarts at 1 in every session, so a key built from the seq alone can collide
// with another device's proposal and silently replay its record.
func proposalID(turn *voice.Turn, prefix string) string {
	return fmt.Sprintf("%s-%s-%d", prefix, turn.SessionID(), turn.Seq())
}

func paymentKey(turn *voice.Turn, prefix, suffix string) string {
	return fmt.Sprintf("%s-%s-%d-%s", prefix, turn.SessionID(), turn.Seq(), suffix)
}

func jsonString(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func names(items []Item) string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Name)
	}
	return strings.Join(out, ", ")
}

func toAllocatorInvoices(in []OpenInvoice) []payments.Invoice {
	out := make([]payments.Invoice, 0, len(in))
	for _, inv := range in {
		out = append(out, payments.Invoice{
			ID: inv.ID, Number: inv.Number,
			Receivable: inv.ReceivablePaise, Paid: inv.PaidPaise,
			IssuedAt: inv.IssuedAt, Status: inv.Status,
		})
	}
	return out
}

// periodRange turns a spoken period into an inclusive time window.
func periodRange(period string, now time.Time) (time.Time, time.Time) {
	switch period {
	case "today":
		start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		return start, now
	case "week":
		return now.AddDate(0, 0, -7), now
	case "month":
		return now.AddDate(0, -1, 0), now
	case "year":
		return now.AddDate(-1, 0, 0), now
	default:
		return now.AddDate(0, 0, -30), now
	}
}
