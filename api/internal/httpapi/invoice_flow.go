package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson/primitive"

	"vocalflow/api/internal/billing"
	"vocalflow/api/internal/models"
	"vocalflow/api/internal/nlu"
)

type invoiceProposal struct {
	CustomerID     string                 `json:"customer_id"`
	CustomerName   string                 `json:"customer_name"`
	CustomerPhone  string                 `json:"customer_phone,omitempty"`
	IsWalkin       bool                   `json:"is_walkin"`
	Lines          []billing.ComputedLine `json:"lines"`
	SubtotalPaise  int64                  `json:"subtotal_paise"`
	TaxPaise       int64                  `json:"tax_paise"`
	CGSTPaise      int64                  `json:"cgst_paise"`
	SGSTPaise      int64                  `json:"sgst_paise"`
	IGSTPaise      int64                  `json:"igst_paise"`
	RoundOffPaise  int64                  `json:"round_off_paise"`
	TotalPaise     int64                  `json:"total_paise"`
	GSTEnabled     bool                   `json:"gst_enabled"`
	GSTInclusive   bool                   `json:"gst_inclusive"`
	PlaceOfSupply  string                 `json:"place_of_supply,omitempty"`
	IdempotencyKey string                 `json:"idempotency_key,omitempty"`
}

type invoiceDraft struct {
	CustomerID    string           `json:"customer_id"`
	CustomerName  string           `json:"customer_name"`
	CustomerPhone string           `json:"customer_phone,omitempty"`
	IsWalkin      bool             `json:"is_walkin"`
	Lines         []nlu.StockDraft `json:"lines"`
	UpdatedAt     time.Time        `json:"updated_at"`
}

func (vc *voiceConn) draftKey() string {
	return fmt.Sprintf("draft:%s:%s", vc.user.ID.Hex(), vc.sessionID)
}

func (vc *voiceConn) loadDraft(ctx context.Context) (invoiceDraft, bool) {
	raw, err := vc.h.rdb.Get(ctx, vc.draftKey()).Bytes()
	if err != nil {
		return invoiceDraft{}, false
	}
	var d invoiceDraft
	if json.Unmarshal(raw, &d) != nil {
		return invoiceDraft{}, false
	}
	return d, true
}

func (vc *voiceConn) storeDraft(ctx context.Context, d invoiceDraft) error {
	d.UpdatedAt = time.Now().UTC()
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return vc.h.rdb.Set(ctx, vc.draftKey(), b, 30*time.Minute).Err()
}

func (vc *voiceConn) clearDraft(ctx context.Context) {
	_ = vc.h.rdb.Del(ctx, vc.draftKey()).Err()
}

func (vc *voiceConn) startInvoice(ctx context.Context, start nlu.InvoiceStart, source string) {
	if start.Walkin {
		c, err := vc.h.repo.WalkinCustomer(ctx, vc.business.ID)
		if err != nil {
			vc.h.log.Error("walkin customer", "err", err)
			vc.fail("INTERNAL", "कैश ग्राहक नहीं मिला।", "Cash customer not found.", true)
			return
		}
		d := invoiceDraft{CustomerID: c.ID.Hex(), CustomerName: c.Name, IsWalkin: true}
		if start.Line != nil && start.Line.AmountMode != "" {
			vc.addOneShotLine(ctx, d, *start.Line, source)
			return
		}
		vc.saveAndSendDraft(ctx, d)
		if start.Line != nil {
			if _, ok := vc.loadDraft(ctx); ok {
				vc.addInvoiceLine(ctx, *start.Line, source)
			}
		}
		return
	}

	name := strings.TrimSpace(start.CustomerName)
	if name == "" {
		_ = vc.send(map[string]any{
			"type":        "clarify",
			"question_hi": "किसका बिल बनाना है? ग्राहक का नाम बोलिए, या “कैश बिल” कहिए।",
			"question_en": "Whose bill is this? Say the customer's name, or \"cash bill\".",
			"options": []map[string]string{
				{"id": "cash", "label_hi": "कैश बिल", "label_en": "cash bill"},
			},
		})
		return
	}

	customer, candidates, err := vc.matchCustomer(ctx, name)
	if err != nil {
		vc.h.log.Error("match customer", "err", err)
		vc.fail("INTERNAL", "ग्राहक नहीं ढूँढ पाए।", "Could not look up the customer.", true)
		return
	}
	// Catalogue rescue: the item may have been said before the name
	// ("Wheat ... Sham") so the head holds both. Pull the known customer
	// out and hand the leftover to the line as its item.
	if customer == nil && len(candidates) == 0 && strings.TrimSpace(name) != "" {
		if rc, leftover, rerr := vc.rescueCustomer(ctx, name); rerr == nil && rc != nil {
			customer = rc
			if start.Line != nil && strings.TrimSpace(start.Line.ItemName) == "" && leftover != "" {
				start.Line.ItemName = leftover
			}
		}
	}

	if customer == nil {
		if len(candidates) > 1 {
			names := make([]string, 0, 2)
			for i := 0; i < len(candidates) && i < 2; i++ {
				names = append(names, candidates[i].Name)
			}
			vc.fail("CUSTOMER_AMBIGUOUS",
				"कौन से "+name+"? "+strings.Join(names, ", या ")+"?",
				"Which "+name+"? "+strings.Join(names, " or ")+"?", true)
			return
		}
		_ = vc.send(map[string]any{
			"type":        "clarify",
			"question_hi": name + " नाम का ग्राहक नहीं मिला। पहले ग्राहक जोड़िए, या “कैश बिल” कहिए।",
			"question_en": "No customer named " + name + ". Add them first, or say \"cash bill\".",
			"options": []map[string]string{
				{"id": "cash", "label_hi": "कैश बिल", "label_en": "cash bill"},
			},
		})
		return
	}

	d := invoiceDraft{
		CustomerID:   customer.ID.Hex(),
		CustomerName: customer.Name,
		IsWalkin:     false,
	}
	if customer.Phone != nil {
		d.CustomerPhone = *customer.Phone
	}
	// A complete one-shot bill ("bill for Sham, 10 kg wheat at 20/kg") goes
	// straight to the confirmation card: no empty-draft card, no line card.
	// Anything partial keeps the incremental draft flow.
	if start.Line != nil && start.Line.AmountMode != "" {
		vc.addOneShotLine(ctx, d, *start.Line, source)
		return
	}
	vc.saveAndSendDraft(ctx, d)
	if start.Line != nil {
		// The owner often says the customer and the first line in one breath:
		// "a new bill for Sham for 10 kgs of wheat at 20 rupees per kg".
		// Add the line once the draft exists; addInvoiceLine revalidates stock.
		if _, ok := vc.loadDraft(ctx); ok {
			vc.addInvoiceLine(ctx, *start.Line, source)
		}
	}
}

// rescueCustomer finds a known customer embedded anywhere in a bill head
// ("Wheat Sham Par" -> Sham + Wheat). The NLU already splits the common
// shapes; this is the catalogue-aware safety net for the rest, so a bill
// never dies just because the item was said before the name.
func (vc *voiceConn) rescueCustomer(ctx context.Context, head string) (*models.Customer, string, error) {
	customers, err := vc.h.repo.ListCustomers(ctx, vc.business.ID, 500)
	if err != nil || len(customers) == 0 {
		return nil, "", err
	}
	toks := strings.Fields(strings.ToLower(head))
	var best *models.Customer
	bestLen, bestStart := 0, -1
	for i := range customers {
		ct := strings.Fields(customers[i].NameNormalized)
		if len(ct) == 0 {
			continue
		}
		for st := 0; st+len(ct) <= len(toks); st++ {
			match := true
			for k := range ct {
				if toks[st+k] != ct[k] {
					match = false
					break
				}
			}
			if match && len(ct) > bestLen {
				best = &customers[i]
				bestLen = len(ct)
				bestStart = st
			}
		}
	}
	if best == nil {
		return nil, "", nil
	}
	var left []string
	for i, t := range toks {
		if i >= bestStart && i < bestStart+bestLen {
			continue
		}
		if nlu.BillNoise(t) {
			continue
		}
		left = append(left, t)
	}
	return best, titleCaseName(strings.Join(left, " ")), nil
}

func (vc *voiceConn) matchCustomer(ctx context.Context, name string) (*models.Customer, []models.Customer, error) {
	customers, err := vc.h.repo.ListCustomers(ctx, vc.business.ID, 500)
	if err != nil {
		return nil, nil, err
	}
	customer, candidates := matchCustomerList(customers, name)
	return customer, candidates, nil
}

func matchCustomerList(customers []models.Customer, name string) (*models.Customer, []models.Customer) {
	n := normalize(name)
	if n == "" {
		return nil, nil
	}

	var exact, prefix, namePrefix []models.Customer
	for i := range customers {
		c := &customers[i]
		switch {
		case c.NameNormalized == n:
			exact = append(exact, *c)
		case strings.HasPrefix(c.NameNormalized, n):
			// The spoken name may omit the rest of a longer customer name.
			prefix = append(prefix, *c)
		case strings.HasPrefix(n, c.NameNormalized+" "):
			// The parser may have carried item words into the name, e.g.
			// "Sham 10 kg wheat". The customer name is still a known prefix.
			namePrefix = append(namePrefix, *c)
		}
	}

	if len(exact) == 1 {
		return &exact[0], nil
	}
	if len(exact) > 1 {
		return nil, exact
	}
	if len(prefix) == 1 {
		return &prefix[0], nil
	}
	if len(prefix) > 1 {
		return nil, prefix
	}
	if len(namePrefix) == 1 {
		return &namePrefix[0], nil
	}
	if len(namePrefix) > 1 {
		return nil, namePrefix
	}

	// Accent/script safety net: "Sham" (heard) vs "Shyam" (saved), or
	// "श्याम" (Devanagari) vs "Shyam" (Latin). One phonetic match resolves;
	// several become a clarifying question, never a guess.
	var sounds []models.Customer
	for i := range customers {
		if phoneticClose(n, customers[i].NameNormalized) {
			sounds = append(sounds, customers[i])
		}
	}
	if len(sounds) == 1 {
		return &sounds[0], nil
	}
	if len(sounds) > 1 {
		return nil, sounds
	}
	return nil, nil
}

func (vc *voiceConn) addInvoiceLine(ctx context.Context, d nlu.StockDraft, source string) {
	draft, ok := vc.loadDraft(ctx)
	if !ok {
		_ = vc.send(map[string]any{
			"type":        "clarify",
			"question_hi": "पहले बिल शुरू कीजिए — “राकेश का बिल बनाओ” या “कैश बिल”।",
			"question_en": "Start a bill first — \"Rakesh's bill\" or \"cash bill\".",
			"options":     []any{},
		})
		return
	}

	items, err := vc.h.repo.ListItems(ctx, vc.business.ID, 500)
	if err != nil {
		vc.h.log.Error("list items", "err", err)
		vc.fail("INTERNAL", "स्टॉक नहीं पढ़ पाए।", "Could not read stock.", true)
		return
	}

	if strings.TrimSpace(d.ItemName) == "" {
		vc.askStockQty(ctx, d, source)
		return
	}

	line, problem, needClarify, needPrice := vc.resolveLineWithCustomerStrip(ctx, items, d)
	if problem != nil {
		vc.fail(problem.code, problem.hi, problem.en, true)
		return
	}
	if needClarify {
		vc.askLineAmountMode(ctx, draft, d)
		return
	}
	if needPrice {
		vc.askLinePrice(ctx, draft, d)
		return
	}

	draft.Lines = append(draft.Lines, line)
	if err := vc.storeDraft(ctx, draft); err != nil {
		vc.h.log.Error("store draft", "err", err)
		vc.fail("INTERNAL", "बिल नहीं बन पाया।", "Could not build the bill.", true)
		return
	}
	vc.sendDraft(ctx, draft)
}

// addOneShotLine handles a complete bill spoken in one breath: the line is
// validated silently and the turn jumps straight to the confirmation card.
// No draft card is shown, so the owner is never asked for things they
// already said.
func (vc *voiceConn) addOneShotLine(ctx context.Context, draft invoiceDraft, d nlu.StockDraft, source string) {
	items, err := vc.h.repo.ListItems(ctx, vc.business.ID, 500)
	if err != nil {
		vc.h.log.Error("list items", "err", err)
		vc.fail("INTERNAL", "स्टॉक नहीं पढ़ पाए।", "Could not read stock.", true)
		return
	}

	line, problem, needClarify, needPrice := vc.resolveLineWithCustomerStrip(ctx, items, d)
	if problem != nil {
		vc.fail(problem.code, problem.hi, problem.en, true)
		return
	}
	if needClarify {
		if err := vc.storeDraft(ctx, draft); err != nil {
			vc.h.log.Error("store draft", "err", err)
			vc.fail("INTERNAL", "बिल नहीं बन पाया।", "Could not build the bill.", true)
			return
		}
		vc.askLineAmountMode(ctx, draft, d)
		return
	}
	if needPrice {
		if err := vc.storeDraft(ctx, draft); err != nil {
			vc.h.log.Error("store draft", "err", err)
			vc.fail("INTERNAL", "बिल नहीं बन पाया।", "Could not build the bill.", true)
			return
		}
		vc.askLinePrice(ctx, draft, d)
		return
	}

	draft.Lines = append(draft.Lines, line)
	if err := vc.storeDraft(ctx, draft); err != nil {
		vc.h.log.Error("store draft", "err", err)
		vc.fail("INTERNAL", "बिल नहीं बन पाया।", "Could not build the bill.", true)
		return
	}
	vc.finalizeInvoice(ctx, source)
}

// lineProblem is a validation failure that becomes a fail card.
type lineProblem struct {
	code, hi, en string
}

// stripCustomerPrefix removes a leading known-customer name from an item
// ("Sham Wheat" -> "Wheat"). A customer name can leak into the item slot when
// the owner says the item before the name; a customer name is never an item,
// so dropping it can only repair, never corrupt.
func (vc *voiceConn) stripCustomerPrefix(ctx context.Context, item string) string {
	customers, err := vc.h.repo.ListCustomers(ctx, vc.business.ID, 500)
	if err != nil || strings.TrimSpace(item) == "" {
		return ""
	}
	n := normalize(item)
	best := ""
	for i := range customers {
		cn := customers[i].NameNormalized
		if cn == "" || !strings.HasPrefix(n, cn+" ") {
			continue
		}
		rest := strings.TrimSpace(n[len(cn):])
		if rest != "" {
			best = rest
		}
	}
	if best == "" {
		return ""
	}
	return titleCaseName(best)
}

// resolveLineWithCustomerStrip validates a line, retrying once with a leaked
// customer prefix removed when the item is otherwise unknown.
func (vc *voiceConn) resolveLineWithCustomerStrip(ctx context.Context, items []models.Item, d nlu.StockDraft) (nlu.StockDraft, *lineProblem, bool, bool) {
	line, problem, needClarify, needPrice := resolveInvoiceLine(items, d)
	if problem != nil && problem.code == "ITEM_NOT_FOUND" {
		if stripped := vc.stripCustomerPrefix(ctx, d.ItemName); stripped != "" {
			d.ItemName = stripped
			return resolveInvoiceLine(items, d)
		}
	}
	return line, problem, needClarify, needPrice
}

// resolveInvoiceLine validates one bill line against the catalogue and
// computes its prices. needClarify is true when the amount is ambiguous
// (rate vs total) and the owner must be asked; needPrice is true when no
// price was said at all and it must be asked.
func resolveInvoiceLine(items []models.Item, d nlu.StockDraft) (nlu.StockDraft, *lineProblem, bool, bool) {
	item, candidates := matchItem(items, d.ItemName)
	if item == nil && len(candidates) > 1 {
		names := make([]string, 0, 2)
		for i := 0; i < len(candidates) && i < 2; i++ {
			names = append(names, candidates[i].Name)
		}
		return d, &lineProblem{"ITEM_AMBIGUOUS",
			"कौन सा आइटम? " + strings.Join(names, ", या ") + "?",
			"Which item? " + strings.Join(names, " or ") + "?"}, false, false
	}
	if item == nil {
		return d, &lineProblem{"ITEM_NOT_FOUND",
			d.ItemName + " स्टॉक में नहीं है। पहले स्टॉक जोड़िए।",
			d.ItemName + " is not in stock. Add it first."}, false, false
	}

	switch {
	case item.Unit == d.Unit:
	case item.PackLabel != "" && strings.EqualFold(d.SpokenUnit, item.PackLabel):
		d.QtyBase = d.Qty * item.PackSize
	default:
		return d, &lineProblem{"UNIT_MISMATCH",
			fmt.Sprintf("%s की इकाई %s है।", item.Name, item.Unit),
			fmt.Sprintf("%s is tracked in %s.", item.Name, item.Unit)}, false, false
	}

	if d.QtyBase <= 0 {
		return d, &lineProblem{"INVALID_QTY", "मात्रा सही नहीं लगी।", "That quantity doesn't look right."}, false, false
	}
	if d.QtyBase > item.QtyOnHand+1e-9 {
		return d, &lineProblem{"INSUFFICIENT_STOCK",
			fmt.Sprintf("%s में सिर्फ %s %s है।", item.Name, formatQty(item.QtyOnHand), item.Unit),
			fmt.Sprintf("Only %s %s of %s in stock.", formatQty(item.QtyOnHand), item.Unit, item.Name)}, false, false
	}

	if d.AmountMode == "" && d.AmountPaise > 0 {
		return d, nil, true, false
	}

	switch d.AmountMode {
	case "rate":
		if d.RatePaise <= 0 {
			return d, &lineProblem{"MISSING_PRICE", "कीमत बताइए — जैसे “चालीस रुपये किलो”।", "Say the price."}, false, true
		}
		d.TotalPaise = int64(math.Round(float64(d.RatePaise) * d.QtyBase))
	case "total":
		if d.TotalPaise <= 0 {
			return d, &lineProblem{"MISSING_PRICE", "कुल रकम बताइए।", "Say the total amount."}, false, true
		}
		d.RatePaise = int64(math.Round(float64(d.TotalPaise) / d.QtyBase))
	default:
		return d, &lineProblem{"MISSING_PRICE", "कीमत बताइए — जैसे “चालीस रुपये किलो”।", "Say the price."}, false, true
	}

	d.ItemID = item.ID.Hex()
	d.ItemName = item.Name
	d.Unit = item.Unit
	d.GSTRateBP = item.GSTRateBP
	return d, nil, false, false
}

// askLinePrice stores the pending line and asks for its missing price.
// The amount-mode question follows naturally if the answer has no rate/total
// cue, so the owner is never asked for something they already said.
func (vc *voiceConn) askLinePrice(ctx context.Context, draft invoiceDraft, d nlu.StockDraft) {
	if err := vc.storeClarify(ctx, pendingClarify{
		Kind: "line_price", Stock: d, Target: "invoice", CreatedAt: time.Now().UTC(),
	}); err != nil {
		vc.h.log.Error("store clarify", "err", err)
	}
	_ = vc.send(map[string]any{
		"type":        "clarify",
		"question_hi": fmt.Sprintf("%s %s %s ka rate kya hai? Jaise 20 rupaye %s, ya kul kitna.", formatQty(d.QtyBase), d.Unit, d.ItemName, d.Unit),
		"question_en": fmt.Sprintf("What is the price of %s %s %s? Say a per-%s rate or the total.", formatQty(d.QtyBase), d.Unit, d.ItemName, d.Unit),
		"options":     []any{},
	})
}

// askLineAmountMode stores the pending line and asks whether the spoken
// amount is a per-unit rate or the line total.
func (vc *voiceConn) askLineAmountMode(ctx context.Context, draft invoiceDraft, d nlu.StockDraft) {
	if err := vc.storeClarify(ctx, pendingClarify{
		Kind: "amount_mode", Stock: d, Target: "invoice", CreatedAt: time.Now().UTC(),
	}); err != nil {
		vc.h.log.Error("store clarify", "err", err)
	}
	items, _ := vc.h.repo.ListItems(ctx, vc.business.ID, 500)
	unit := d.Unit
	if item, _ := matchItem(items, d.ItemName); item != nil {
		unit = item.Unit
	}
	asRate := int64(math.Round(float64(d.AmountPaise) * d.QtyBase))
	_ = vc.send(map[string]any{
		"type": "clarify",
		"question_hi": fmt.Sprintf("%s प्रति %s (कुल %s), या कुल %s?",
			formatINR(d.AmountPaise), unit, formatINR(asRate), formatINR(d.AmountPaise)),
		"question_en": fmt.Sprintf("%s per %s (total %s), or %s in total?",
			formatINR(d.AmountPaise), unit, formatINR(asRate), formatINR(d.AmountPaise)),
		"options": []map[string]string{
			{"id": "rate", "label_hi": "प्रति " + unit, "label_en": "per " + unit},
			{"id": "total", "label_hi": "कुल " + formatINR(d.AmountPaise), "label_en": "total " + formatINR(d.AmountPaise)},
		},
	})
}

func (vc *voiceConn) saveAndSendDraft(ctx context.Context, d invoiceDraft) {
	if err := vc.storeDraft(ctx, d); err != nil {
		vc.h.log.Error("store draft", "err", err)
		vc.fail("INTERNAL", "बिल नहीं बन पाया।", "Could not build the bill.", true)
		return
	}
	vc.sendDraft(ctx, d)
}

func (vc *voiceConn) sendDraft(ctx context.Context, d invoiceDraft) {
	customer := map[string]any{
		"name": d.CustomerName, "phone": d.CustomerPhone, "is_walkin": d.IsWalkin,
	}

	if len(d.Lines) == 0 {
		_ = vc.send(map[string]any{
			"type": "draft", "kind": "invoice", "customer": customer, "lines": []any{},
			"totals": nil, "gst_enabled": vc.business.GSTEnabled,
			"hint_hi": "अब सामान बोलिए — जैसे “दस किलो चावल चालीस रुपये किलो”। खत्म करने के लिए “बस” कहिए।",
			"hint_en": "Now say the items. Say \"bas\" when done.",
		})
		return
	}

	res, err := vc.computeDraft(d)
	if err != nil {
		vc.fail("INVALID_BILL", "बिल की गणना नहीं हो पाई।", "Could not total the bill.", true)
		return
	}

	warnings := make([]string, 0, 1)
	if vc.business.GSTEnabled {
		allZero := true
		for _, l := range res.Lines {
			if l.GSTRateBP > 0 {
				allZero = false
				break
			}
		}
		if allZero {
			warnings = append(warnings, "gst_rate_unset")
		}
	}

	_ = vc.send(map[string]any{
		"type": "draft", "kind": "invoice", "customer": customer,
		"lines": res.Lines,
		"totals": map[string]any{
			"subtotal_paise": res.SubtotalPaise, "tax_paise": res.TaxPaise,
			"cgst_paise": res.CGSTPaise, "sgst_paise": res.SGSTPaise, "igst_paise": res.IGSTPaise,
			"round_off_paise": res.RoundOffPaise, "total_paise": res.TotalPaise,
		},
		"gst_enabled": vc.business.GSTEnabled,
		"warnings":    warnings,
		"hint_hi":     "और सामान बोलिए, या “बस” कहकर बिल पक्का कीजिए।",
		"hint_en":     "Say more items, or \"bas\" to finalise.",
	})
}

func (vc *voiceConn) computeDraft(d invoiceDraft) (billing.Result, error) {
	inputs := make([]billing.LineInput, 0, len(d.Lines))
	for _, l := range d.Lines {
		inputs = append(inputs, billing.LineInput{
			ItemID:      l.ItemID,
			Name:        l.ItemName,
			Qty:         l.QtyBase,
			Unit:        l.Unit,
			AmountMode:  l.AmountMode,
			RatePaise:   l.RatePaise,
			AmountPaise: l.TotalPaise,
			GSTRateBP:   l.GSTRateBP,
		})
	}
	return billing.Compute(inputs, vc.business.GSTEnabled, vc.business.GSTInclusive, true)
}

func (vc *voiceConn) finalizeInvoice(ctx context.Context, source string) {
	draft, ok := vc.loadDraft(ctx)
	if !ok || len(draft.Lines) == 0 {
		_ = vc.send(map[string]any{
			"type":        "clarify",
			"question_hi": "बिल में अभी कुछ नहीं है। सामान बोलिए, जैसे “दस किलो चावल चालीस रुपये किलो”।",
			"question_en": "The bill is empty. Say an item first.",
			"options":     []any{},
		})
		return
	}

	res, err := vc.computeDraft(draft)
	if err != nil {
		vc.fail("INVALID_BILL", "बिल की गणना नहीं हो पाई।", "Could not total the bill.", true)
		return
	}

	ip := &invoiceProposal{
		CustomerID:     draft.CustomerID,
		CustomerName:   draft.CustomerName,
		CustomerPhone:  draft.CustomerPhone,
		IsWalkin:       draft.IsWalkin,
		Lines:          res.Lines,
		SubtotalPaise:  res.SubtotalPaise,
		TaxPaise:       res.TaxPaise,
		CGSTPaise:      res.CGSTPaise,
		SGSTPaise:      res.SGSTPaise,
		IGSTPaise:      res.IGSTPaise,
		RoundOffPaise:  res.RoundOffPaise,
		TotalPaise:     res.TotalPaise,
		GSTEnabled:     vc.business.GSTEnabled,
		GSTInclusive:   vc.business.GSTInclusive,
		PlaceOfSupply:  vc.business.StateCode,
		IdempotencyKey: randomID(),
	}

	prop := proposal{
		ID:        randomID(),
		Intent:    "invoice.create",
		Invoice:   ip,
		Source:    source,
		CreatedAt: time.Now().UTC(),
	}
	if err := vc.storeProposal(ctx, prop); err != nil {
		vc.h.log.Error("store invoice proposal", "err", err)
		vc.fail("INTERNAL", "बिल नहीं बन पाया।", "Could not prepare the bill.", true)
		return
	}
	vc.sendProposal(prop)
}

func (vc *voiceConn) commitInvoice(ctx context.Context, ip invoiceProposal) (*models.Invoice, error) {
	customerID, err := primitive.ObjectIDFromHex(ip.CustomerID)
	if err != nil {
		return nil, errInvoiceCustomer
	}

	now := time.Now().UTC()
	invID := primitive.NewObjectID()

	lines := make([]models.InvoiceLine, 0, len(ip.Lines))
	movements := make([]models.StockMovement, 0, len(ip.Lines))

	for _, l := range ip.Lines {
		var itemID primitive.ObjectID
		if l.ItemID != "" {
			itemID, _ = primitive.ObjectIDFromHex(l.ItemID)
		}
		lines = append(lines, models.InvoiceLine{
			ItemID: itemID, Name: l.Name, Qty: l.Qty, Unit: l.Unit, AmountMode: l.AmountMode,
			RatePaise: l.RatePaise, LineAmountPaise: l.LineAmountPaise, RateIsDerived: l.RateIsDerived,
			GSTRateBP: l.GSTRateBP, TaxablePaise: l.TaxablePaise,
			CGSTPaise: l.CGSTPaise, SGSTPaise: l.SGSTPaise, IGSTPaise: l.IGSTPaise,
			LineTotalPaise: l.LineTotalPaise,
		})
		if !itemID.IsZero() {
			movements = append(movements, models.StockMovement{
				ID: primitive.NewObjectID(), ItemID: itemID, Type: "sale",
				QtyDelta: -l.Qty, Unit: l.Unit,
				UnitPricePaise: l.RatePaise, TotalPaise: l.LineTotalPaise,
				CreatedBy: vc.user.ID, TurnID: vc.turnID,
			})
		}
	}

	snapshot := models.CustomerSnapshot{Name: ip.CustomerName, Phone: ip.CustomerPhone}
	if c, err := vc.h.repo.CustomerByID(ctx, vc.business.ID, customerID); err == nil {
		snapshot.Name = c.Name
		if c.Phone != nil {
			snapshot.Phone = *c.Phone
		}
		snapshot.GSTIN = c.GSTIN
		snapshot.StateCode = c.Address.StateCode
	}

	inv := &models.Invoice{
		ID: invID, BusinessID: vc.business.ID,
		FY: billing.FinancialYear(now), CustomerID: customerID, IsWalkin: ip.IsWalkin,
		CustomerSnapshot: snapshot, Lines: lines,
		GSTEnabled: ip.GSTEnabled, GSTInclusive: ip.GSTInclusive, PlaceOfSupply: ip.PlaceOfSupply,
		SubtotalPaise: ip.SubtotalPaise, TaxPaise: ip.TaxPaise,
		CGSTPaise: ip.CGSTPaise, SGSTPaise: ip.SGSTPaise, IGSTPaise: ip.IGSTPaise,
		RoundOffPaise: ip.RoundOffPaise, TotalPaise: ip.TotalPaise,
		AdvanceAppliedPaise: 0, ReceivablePaise: ip.TotalPaise,
		AmountInWords: billing.InWords(ip.TotalPaise),
		Status:        "unpaid", PaidPaise: 0,
		IdempotencyKey: ip.IdempotencyKey,
		CreatedBy:      vc.user.ID, TurnID: vc.turnID,
		IssuedAt: now, CreatedAt: now,
	}

	debit := &models.LedgerEntry{
		ID: primitive.NewObjectID(), EntryType: "debit",
		AmountPaise: ip.TotalPaise, Reason: "invoice",
		ReferenceKind: "invoice", ReferenceID: invID,
	}

	return vc.h.repo.CreateInvoice(ctx, inv, movements, debit, vc.invoicePrefix())
}

func (vc *voiceConn) invoicePrefix() string {
	if vc.business.InvoicePrefix != "" {
		return vc.business.InvoicePrefix
	}
	parts := strings.Fields(vc.business.Name)
	var b strings.Builder
	for _, p := range parts {
		r := []rune(p)
		if len(r) > 0 {
			b.WriteRune(r[0])
		}
		if b.Len() >= 4 {
			break
		}
	}
	out := strings.ToUpper(b.String())
	if out == "" {
		return "VF"
	}
	return out
}

func readbackInvoice(ip invoiceProposal) string {
	return fmt.Sprintf("%d लाइन, कुल %s", len(ip.Lines), formatINR(ip.TotalPaise))
}
