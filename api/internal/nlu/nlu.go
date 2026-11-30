package nlu

import (
	"regexp"
	"strings"
)

type Intent string

const (
	IntentCustomerCreate  Intent = "customer.create"
	IntentCustomerDelete  Intent = "customer.delete"
	IntentItemDelete      Intent = "item.delete"
	IntentInvoiceVoid     Intent = "invoice.void"
	IntentPaymentVoid     Intent = "payment.void"
	IntentStockAdd        Intent = "stock.add"
	IntentStockAdjust     Intent = "stock.adjust"
	IntentInvoiceStart    Intent = "invoice.start"
	IntentInvoiceFinalize Intent = "invoice.finalize"
	IntentPaymentRecord   Intent = "payment.record"
	IntentLedgerQuery     Intent = "ledger.query"
	IntentStockQuery      Intent = "stock.query"
	IntentSalesQuery      Intent = "sales.query"
	IntentLowStockQuery   Intent = "low_stock.query"
	IntentConfirm         Intent = "confirm"
	IntentDeny            Intent = "deny"
	IntentCancel          Intent = "cancel"
	IntentNoteCreate      Intent = "note.create"
	IntentUnknown         Intent = "unknown"
)

type InvoiceStart struct {
	CustomerName string      `json:"customer_name,omitempty"`
	Walkin       bool        `json:"walkin,omitempty"`
	Line         *StockDraft `json:"line,omitempty"`
}

type CustomerDraft struct {
	Name    string `json:"name,omitempty"`
	Phone   string `json:"phone,omitempty"`
	Address string `json:"address,omitempty"`
}

type CustomerDelete struct {
	CustomerName string `json:"customer_name,omitempty"`
}

type ItemDelete struct {
	ItemName string `json:"item_name,omitempty"`
}

type InvoiceVoid struct {
	CustomerName string `json:"customer_name,omitempty"`
	Number       string `json:"number,omitempty"`
}

type PaymentVoid struct {
	CustomerName string `json:"customer_name,omitempty"`
	AmountPaise  int64  `json:"amount_paise,omitempty"`
}

type Result struct {
	Intent     Intent          `json:"intent"`
	Note       string          `json:"note,omitempty"`
	Customer   *CustomerDraft  `json:"customer,omitempty"`
	Delete     *CustomerDelete `json:"delete,omitempty"`
	ItemDel    *ItemDelete     `json:"item_delete,omitempty"`
	InvVoid    *InvoiceVoid    `json:"invoice_void,omitempty"`
	PayVoid    *PaymentVoid    `json:"payment_void,omitempty"`
	Stock      *StockDraft     `json:"stock,omitempty"`
	Invoice    *InvoiceStart   `json:"invoice,omitempty"`
	Payment    *PaymentDraft   `json:"payment,omitempty"`
	Ledger     *LedgerQuery    `json:"ledger,omitempty"`
	Query      *Query          `json:"query,omitempty"`
	Confidence float64         `json:"confidence"`
	Raw        string          `json:"raw"`
}

var (
	confirmWords = map[string]bool{
		"haan": true, "han": true, "ha": true, "yes": true, "yeah": true, "yep": true,
		"theek": true, "thik": true, "sahi": true, "ok": true, "okay": true,
		"save": true, "bilkul": true, "correct": true, "हाँ": true,
		"हां": true, "ठीक": true, "सही": true, "बिल्कुल": true,
	}
	denyWords = map[string]bool{
		"nahi": true, "nahin": true, "na": true, "no": true, "nope": true,
		"galat": true, "cancel": true, "ruko": true, "mat": true, "band": true,
		"नहीं": true, "नही": true, "गलत": true, "रुको": true, "रद्द": true,
	}
	cancelWords = map[string]bool{
		"cancel": true, "ruko": true, "band": true, "chhodo": true, "chodo": true,
		"रद्द": true, "रुको": true, "छोड़ो": true,
	}

	customerNouns = []string{"customer", "grahak", "ग्राहक", "ग्राहक", "कस्टमर"}
	deleteVerbs   = []string{"delete", "deletes", "deleted", "remove", "hatao", "hata", "mitao", "डिलीट", "हटाओ", "मिटाओ"}
	addVerbs      = []string{"add", "jodo", "jod", "jodna", "new", "naya", "nayi", "make", "create", "named", "called", "बनाओ", "जोड़", "नया", "नई", "एड"}

	commandWords = map[string]bool{
		"add": true, "customer": true, "grahak": true, "new": true, "naya": true,
		"nayi": true, "jodo": true, "jod": true, "jodna": true, "banao": true,
		"create": true, "karo": true, "kar": true, "do": true, "please": true,
		"make": true, "named": true, "called": true, "name": true, "naam": true,
		"ग्राहक": true, "नया": true, "नई": true, "जोड़ें": true, "जोड़": true,
		"बनाओ": true, "करो": true, "नाम": true,
		"एड": true, "कस्टमर": true,
	}

	separatorWords = map[string]bool{
		"phone": true, "mobile": true, "number": true, "no": true, "email": true,
		"address": true, "pata": true, "नंबर": true, "मोबाइल": true, "फोन": true,
		"ईमेल": true, "पता": true, "एड्रेस": true,
	}
	addressWords = map[string]bool{
		"address": true, "pata": true, "पता": true, "एड्रेस": true,
	}

	digitWords = map[string]string{
		"zero": "0", "oh": "0", "o": "0", "shunya": "0", "sunya": "0", "शून्य": "0",
		"one": "1", "ek": "1", "एक": "1",
		"two": "2", "do": "2", "दो": "2",
		"three": "3", "teen": "3", "तीन": "3",
		"four": "4", "chaar": "4", "char": "4", "चार": "4",
		"five": "5", "paanch": "5", "panch": "5", "पाँच": "5", "पांच": "5",
		"six": "6", "chhah": "6", "chhe": "6", "छह": "6", "छः": "6",
		"seven": "7", "saat": "7", "सात": "7",
		"eight": "8", "aath": "8", "आठ": "8",
		"nine": "9", "nau": "9", "नौ": "9",
	}

	nonDigits   = regexp.MustCompile(`[^0-9]`)
	spaces      = regexp.MustCompile(`\s+`)
	punctuation = regexp.MustCompile(`[,.!?;:"']`)
)

// HasSpokenNumber reports whether the text contains a number in any form:
// ASCII/Devanagari digits ("98765", "२००"), English number words ("nine",
// "twenty") or Hindi number words ("nau", "das"). Used to recognise an
// attempted phone-number answer even when it is too short to be valid.
func HasSpokenNumber(text string) bool {
	clean := strings.ToLower(strings.TrimSpace(text))
	clean = punctuation.ReplaceAllString(clean, " ")
	for _, r := range clean {
		if (r >= '0' && r <= '9') || (r >= '०' && r <= '९') {
			return true
		}
	}
	for _, w := range strings.Fields(spaces.ReplaceAllString(clean, " ")) {
		if _, ok := numWords[w]; ok {
			return true
		}
		if _, ok := multiplierWords[w]; ok {
			return true
		}
		if _, ok := fractionWords[w]; ok {
			return true
		}
		if _, ok := literalNumber(w); ok {
			return true
		}
	}
	return false
}

// Parse is the deterministic first pass. It covers the commands the MVP needs
// and returns IntentUnknown rather than guessing, so the caller can ask one
// clarifying question or fall through to the model.
func Parse(raw string) Result {
	clean := strings.ToLower(strings.TrimSpace(raw))
	clean = punctuation.ReplaceAllString(clean, " ")
	clean = spaces.ReplaceAllString(clean, " ")
	// STT glues quantities to units ("100kg"): split them before any rule
	// runs so every rule sees the same tokens.
	words := SplitGluedNumberUnits(strings.Fields(clean))

	p := Result{Intent: IntentUnknown, Raw: strings.TrimSpace(raw)}

	if len(words) == 0 {
		return p
	}

	if anyInFirstTwo(words, cancelWords) {
		p.Intent = IntentCancel
		p.Confidence = 0.95
		return p
	}
	if anyInFirstTwo(words, denyWords) {
		p.Intent = IntentDeny
		p.Confidence = 0.95
		return p
	}
	if anyInFirstTwo(words, confirmWords) {
		p.Intent = IntentConfirm
		p.Confidence = 0.95
		return p
	}

	if body, ok := parseNote(raw); ok {
		p.Intent = IntentNoteCreate
		p.Note = body
		p.Confidence = 0.9
		return p
	}

	if isInvoiceFinalize(words) {
		p.Intent = IntentInvoiceFinalize
		p.Confidence = 0.9
		return p
	}

	if invVoid, ok := parseInvoiceVoid(words); ok {
		p.Intent = IntentInvoiceVoid
		p.InvVoid = invVoid
		p.Confidence = 0.9
		if invVoid.CustomerName == "" && invVoid.Number == "" {
			p.Confidence = 0.5
		}
		return p
	}

	if payVoid, ok := parsePaymentVoid(words); ok {
		p.Intent = IntentPaymentVoid
		p.PayVoid = payVoid
		p.Confidence = 0.85
		return p
	}

	if del, ok := parseItemDelete(words); ok {
		p.Intent = IntentItemDelete
		p.ItemDel = del
		p.Confidence = 0.9
		if del.ItemName == "" {
			p.Confidence = 0.5
		}
		return p
	}

	if looksLikePayment(words) {
		p.Intent = IntentPaymentRecord
		p.Payment = parsePayment(words)
		p.Confidence = 0.85
		return p
	}

	if looksLikeLedgerQuery(words) {
		p.Intent = IntentLedgerQuery
		p.Ledger = parseLedgerQuery(words)
		p.Confidence = 0.85
		return p
	}

	if q, ok := parseQuery(words); ok {
		p.Query = q
		p.Confidence = 0.85
		switch q.Kind {
		case QueryStock:
			p.Intent = IntentStockQuery
		case QuerySales:
			p.Intent = IntentSalesQuery
		case QueryLowStock:
			p.Intent = IntentLowStockQuery
		}
		return p
	}

	if inv, ok := parseInvoiceStart(words); ok {
		p.Intent = IntentInvoiceStart
		p.Invoice = inv
		p.Confidence = 0.9
		return p
	}

	if stock, ok := ParseStock(words); ok {
		p.Intent = IntentStockAdd
		if containsAny(strings.Join(words, " "), adjustWords) {
			p.Intent = IntentStockAdjust
			stock.Reason = "adjustment"
		}
		p.Stock = stock
		p.Confidence = 0.85
		if stock.AmountMode == "" {
			p.Confidence = 0.7
		}
		return p
	}

	if del, ok := parseCustomerDelete(words); ok {
		p.Intent = IntentCustomerDelete
		p.Delete = del
		p.Confidence = 0.9
		if del.CustomerName == "" {
			p.Confidence = 0.5
		}
		return p
	}

	if looksLikeCustomerCommand(words) {
		// An explicit stock noun beats the customer guess: "create a stock
		// of wheat" is a quantity-less stock command, not a person named
		// "Stock Of Wheat". The voice layer asks for the quantity next.
		if hasItemNoun(words) && !hasCustomerNoun(words) {
			p.Intent = IntentStockAdd
			p.Stock = &StockDraft{ItemName: ParseStockName(words)}
			p.Confidence = 0.6
			return p
		}
		draft := extractCustomer(words)
		if draft.Name != "" || draft.Phone != "" {
			p.Intent = IntentCustomerCreate
			p.Customer = draft
			p.Confidence = 0.9
			if draft.Phone == "" {
				p.Confidence = 0.7
			}
			if len(strings.Fields(draft.Name)) < 2 && draft.Phone == "" {
				p.Confidence = 0.5
			}
			return p
		}
	}

	return p
}

func parseNote(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	lower := strings.ToLower(trimmed)
	prefixes := []string{
		"add a note", "add note", "note:", "note ", "write a note", "write note",
		"likh do", "likh:", "yaad rakho", "remember:",
	}
	for _, prefix := range prefixes {
		if strings.HasPrefix(lower, prefix) {
			body := strings.TrimSpace(trimmed[len(prefix):])
			body = strings.TrimLeft(body, ": -")
			if body != "" {
				return strings.TrimSpace(body), true
			}
		}
	}
	return "", false
}

// anyInFirstTwo is deliberately asymmetric: negation is checked before
// affirmation by the caller, so "haan nahi" is a correction, not a yes.
func anyInFirstTwo(words []string, set map[string]bool) bool {
	limit := len(words)
	if limit > 2 {
		limit = 2
	}
	for i := 0; i < limit; i++ {
		if set[words[i]] {
			return true
		}
	}
	return false
}

var deleteNoise = map[string]bool{"delete": true, "deletes": true, "deleted": true, "remove": true,
	"hatao": true, "hata": true, "mitao": true,
	"डिलीट": true, "हटाओ": true, "मिटाओ": true,
	"please": true, "kripya": true, "ji": true,
	"ka": true, "ki": true, "ke": true, "ko": true, "ne": true, "se": true,
	"का": true, "की": true, "के": true, "को": true,
	"the": true, "a": true, "an": true, "from": true,
}

func hasCustomerNoun(words []string) bool {
	for _, w := range words {
		if customerNounsContains(w) {
			return true
		}
	}
	return false
}

func hasItemNoun(words []string) bool {
	for _, w := range words {
		if itemNouns[w] {
			return true
		}
	}
	return false
}

// parseStockName extracts the item from a quantity-less stock command:
// "create a stock of wheat" → "Wheat". Verbs, fillers and the stock nouns
// themselves are dropped; what remains is the item.
func ParseStockName(words []string) string {
	var parts []string
outer:
	for _, w := range words {
		if itemNouns[w] || commandWords[w] || fillerWords[w] || deleteNoise[w] || separatorWords[w] {
			continue
		}
		if currencyWords[w] || stockCueWord(w) || nameNoise[w] {
			continue
		}
		if looksNumeric(w) || isUnitWord(w) || isNumberWord(w) {
			continue
		}
		for _, v := range addVerbs {
			if w == v {
				continue outer
			}
		}
		parts = append(parts, w)
	}
	return titleCase(strings.Join(parts, " "))
}

// parseCustomerDelete matches "delete Shyam customer", "Shyam ko delete karo",
// "remove customer Sham". It runs before the create-customer rule so a delete
// is never mistaken for an add.
func parseCustomerDelete(words []string) (*CustomerDelete, bool) {
	hasDelete := false
	for _, w := range words {
		if _, ok := deleteNoise[w]; ok {
			if w == "delete" || w == "deletes" || w == "deleted" || w == "remove" ||
				w == "hatao" || w == "hata" || w == "mitao" ||
				w == "डिलीट" || w == "हटाओ" || w == "मिटाओ" {
				hasDelete = true
				break
			}
		}
	}
	if !hasDelete {
		return nil, false
	}
	out := &CustomerDelete{}
	var parts []string
	for _, w := range words {
		if deleteNoise[w] || commandWords[w] || fillerWords[w] || customerNounsContains(w) {
			continue
		}
		if looksNumeric(w) {
			continue
		}
		parts = append(parts, w)
	}
	out.CustomerName = titleCase(strings.Join(parts, " "))
	return out, true
}

var voidVerbs = map[string]bool{
	"void": true, "delete": true, "deletes": true, "deleted": true, "remove": true,
	"hatao": true, "hata": true, "mitao": true,
	"डिलीट": true, "हटाओ": true, "मिटाओ": true, "रद्द": true,
}

var itemNouns = map[string]bool{
	"item": true, "items": true, "stock": true, "maal": true, "saman": true,
	"samaan": true, "product": true, "products": true,
	"आइटम": true, "स्टॉक": true, "माल": true, "सामान": true,
}

func hasVoidVerb(words []string) bool {
	for _, w := range words {
		if voidVerbs[w] {
			return true
		}
	}
	return false
}

func hasBillNoun(words []string) bool {
	for _, w := range words {
		if invoiceWords[w] {
			return true
		}
	}
	return false
}

// parseInvoiceVoid matches "void Sham's bill", "delete bill", "Sham ka bill
// hatao". Bare "cancel (bill)" is intentionally NOT a void: cancel abandons
// whatever is in flight (draft/proposal), while void/delete erases a saved
// bill. The verb + bill-noun combination keeps the two apart.
func parseInvoiceVoid(words []string) (*InvoiceVoid, bool) {
	if !hasVoidVerb(words) || !hasBillNoun(words) {
		return nil, false
	}
	out := &InvoiceVoid{}
	var parts []string
	for _, w := range words {
		if voidVerbs[w] || invoiceWords[w] || deleteNoise[w] || commandWords[w] || fillerWords[w] {
			continue
		}
		if w == "s" {
			continue
		}
		if looksNumeric(w) {
			if out.Number == "" {
				out.Number = asciiDigits(w)
			}
			continue
		}
		parts = append(parts, w)
	}
	out.CustomerName = titleCase(strings.Join(parts, " "))
	return out, true
}

var paymentVoidNouns = map[string]bool{
	"payment": true, "payments": true, "jama": true, "jamaa": true, "receipt": true,
	"जमा": true, "भुगतान": true,
}

// parsePaymentVoid matches "void Sham's 500 payment", "delete payment".
// Bare "cancel payment" stays a discard (IntentCancel runs first).
func parsePaymentVoid(words []string) (*PaymentVoid, bool) {
	if !hasVoidVerb(words) {
		return nil, false
	}
	hasNoun := false
	for _, w := range words {
		if paymentVoidNouns[w] {
			hasNoun = true
			break
		}
	}
	if !hasNoun {
		return nil, false
	}
	var kept []string
	for _, w := range words {
		if voidVerbs[w] || w == "s" {
			continue
		}
		kept = append(kept, w)
	}
	d := parsePayment(kept)
	return &PaymentVoid{CustomerName: d.CustomerName, AmountPaise: d.AmountPaise}, true
}

// parseItemDelete matches "delete wheat from stock", "remove item chawal".
// A bare name ("delete wheat") stays a customer delete for compatibility;
// the voice handler falls back to the item catalogue when no customer
// matches. Quantity/unit words opt out so "remove 10 kg wheat" still parses
// as a stock adjustment.
func parseItemDelete(words []string) (*ItemDelete, bool) {
	hasDelete := false
	for _, w := range words {
		if voidVerbs[w] {
			hasDelete = true
			break
		}
	}
	if !hasDelete {
		return nil, false
	}
	hasNoun := false
	for _, w := range words {
		if itemNouns[w] {
			hasNoun = true
			break
		}
		if isUnitWord(w) || isNumberWord(w) {
			return nil, false
		}
	}
	if !hasNoun {
		return nil, false
	}
	out := &ItemDelete{}
	var parts []string
	for _, w := range words {
		if voidVerbs[w] || itemNouns[w] || deleteNoise[w] || commandWords[w] || fillerWords[w] {
			continue
		}
		if looksNumeric(w) {
			continue
		}
		parts = append(parts, w)
	}
	out.ItemName = titleCase(strings.Join(parts, " "))
	return out, true
}

func customerNounsContains(w string) bool {
	for _, noun := range customerNouns {
		if w == noun {
			return true
		}
	}
	return false
}

func looksLikeCustomerCommand(words []string) bool {
	hasNoun := false
	hasVerb := false
	for _, w := range words {
		for _, n := range customerNouns {
			if w == n {
				hasNoun = true
			}
		}
		for _, v := range addVerbs {
			if w == v {
				hasVerb = true
			}
		}
	}
	if hasNoun {
		return true
	}
	// "Rakesh Sharma jodo" has a verb but no noun.
	return hasVerb && len(words) > 1
}

func extractCustomer(words []string) *CustomerDraft {
	d := &CustomerDraft{}

	phone, phoneAt := findPhone(words)
	d.Phone = phone

	span := 0
	if phoneAt >= 0 {
		span = phoneSpan(words, phoneAt)
	}

	var nameParts, addressParts []string
	inAddress := false

	for i, w := range words {
		if phoneAt >= 0 && i >= phoneAt && i < phoneAt+span {
			continue
		}
		// Everything after the phone number is treated as address: at a counter,
		// "Rakesh Sharma 98765... MG Road" means the address, not a four-word name.
		if phoneAt >= 0 && i == phoneAt+span {
			inAddress = true
		}
		if commandWords[w] || fillerWords[w] {
			continue
		}
		if addressWords[w] {
			inAddress = true
			continue
		}
		if separatorWords[w] {
			continue
		}
		if strings.Contains(w, "@") {
			continue
		}
		if inAddress {
			addressParts = append(addressParts, w)
			continue
		}
		if phone != "" && looksNumeric(w) {
			continue
		}
		nameParts = append(nameParts, w)
	}

	d.Name = titleCase(strings.TrimSpace(strings.Join(nameParts, " ")))
	d.Address = strings.TrimSpace(strings.Join(addressParts, " "))
	return d
}

var devDigitReplacer = strings.NewReplacer(
	"०", "0", "१", "1", "२", "2", "३", "3", "४", "4",
	"५", "5", "६", "6", "७", "7", "८", "8", "९", "9",
)

// asciiDigits folds Devanagari digits to ASCII so "९८७६५" parses exactly
// like "98765". Everything else passes through untouched.
func asciiDigits(s string) string {
	return devDigitReplacer.Replace(s)
}

// PhoneDigitRuns converts a spoken or typed number to digits, in order,
// stopping at the first non-numeric word: "98765 43210" and "nine eight
// seven" both yield digit runs, while "call me later" yields nothing.
// Devanagari digits and Hindi number words are included.
func PhoneDigitRuns(text string) string {
	var b strings.Builder
	started := false
	for _, w := range strings.Fields(strings.ToLower(strings.TrimSpace(text))) {
		var digits string
		if nd := nonDigits.ReplaceAllString(asciiDigits(w), ""); nd != "" && !hasLetter(w) {
			digits = nd
		} else if d, ok := digitWords[w]; ok {
			digits = d
		} else {
			if started {
				break
			}
			continue
		}
		started = true
		b.WriteString(digits)
	}
	return b.String()
}

// ExtractPhone is used by the voice clarification flow when the owner answers a
// "what is the phone number?" question with just the digits.
func ExtractPhone(text string) string {
	clean := strings.ToLower(strings.TrimSpace(text))
	clean = punctuation.ReplaceAllString(clean, " ")
	words := strings.Fields(clean)
	phone, _ := findPhone(words)
	return phone
}

func findPhone(words []string) (string, int) {
	// A literal run of digits wins.
	for i, w := range words {
		digits := nonDigits.ReplaceAllString(asciiDigits(w), "")
		if len(digits) == 10 && digits[0] >= '6' && digits[0] <= '9' {
			return digits, i
		}
		if len(digits) == 12 && strings.HasPrefix(digits, "91") {
			return digits[2:], i
		}
	}

	// Indian grouping: consecutive digit tokens glue together, so both
	// "98765 43210" and "9876, 543210" resolve to one number. A glued run
	// longer than a phone number restarts at the current token, so a
	// quantity ("200 9876543210") cannot swallow the number.
	var g strings.Builder
	gstart := -1
	glued := func() (string, int, bool) {
		str := g.String()
		if len(str) == 10 && str[0] >= '6' && str[0] <= '9' {
			return str, gstart, true
		}
		if len(str) == 12 && strings.HasPrefix(str, "91") {
			return str[2:], gstart, true
		}
		return "", -1, false
	}
	for i, w := range words {
		if hasLetter(w) {
			if str, st, ok := glued(); ok {
				return str, st
			}
			g.Reset()
			gstart = -1
			continue
		}
		digits := nonDigits.ReplaceAllString(w, "")
		if digits == "" {
			continue
		}
		if gstart == -1 {
			gstart = i
		}
		g.WriteString(digits)
		if len(g.String()) > 12 {
			g.Reset()
			gstart = i
			g.WriteString(digits)
		}
		if str, st, ok := glued(); ok {
			return str, st
		}
	}

	// Otherwise consume spoken digit words.
	var b strings.Builder
	start := -1
	for i, w := range words {
		d, ok := digitWords[w]
		if !ok {
			if b.Len() > 0 && len(b.String()) < 10 && start >= 0 {
				// A non-digit inside a digit run breaks it.
				b.Reset()
				start = -1
			}
			continue
		}
		if start == -1 {
			start = i
		}
		b.WriteString(d)
		if b.Len() == 10 {
			s := b.String()
			if s[0] >= '6' && s[0] <= '9' {
				return s, start
			}
			b.Reset()
			start = -1
		}
	}
	return "", -1
}

func hasLetter(w string) bool {
	for _, r := range w {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= 'अ' && r <= 'ह') {
			return true
		}
	}
	return false
}

func phoneSpan(words []string, at int) int {
	if at < 0 || at >= len(words) {
		return 0
	}
	// Cover the literal token, or the run of spoken digit words.
	if len(nonDigits.ReplaceAllString(words[at], "")) >= 10 {
		return 1
	}
	// Cover a glued Indian grouping ("98765 43210"): span the digit tokens.
	glued := 0
	for i := at; i < len(words); i++ {
		if hasLetter(words[i]) || nonDigits.ReplaceAllString(asciiDigits(words[i]), "") == "" {
			break
		}
		glued++
	}
	if glued > 1 {
		return glued
	}
	n := 0
	for i := at; i < len(words); i++ {
		if _, ok := digitWords[words[i]]; !ok {
			break
		}
		n++
		if n >= 10 {
			break
		}
	}
	if n == 0 {
		return 1
	}
	return n
}

func looksNumeric(w string) bool {
	if w == "" {
		return false
	}
	for _, r := range w {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func titleCase(s string) string {
	parts := strings.Fields(s)
	for i, p := range parts {
		r := []rune(p)
		if len(r) == 0 {
			continue
		}
		// Leave Devanagari untouched.
		if r[0] >= 'a' && r[0] <= 'z' {
			r[0] = r[0] - 32
		}
		parts[i] = string(r)
	}
	return strings.Join(parts, " ")
}

var invoiceWords = map[string]bool{
	"bill": true, "bills": true, "invoice": true, "बिल": true,
}

var invoiceNoise = map[string]bool{
	"banao": true, "bana": true, "banaao": true, "karo": true, "kar": true, "start": true,
	"shuru": true, "naya": true, "nayi": true, "new": true, "create": true, "make": true,
	"banado": true, "banade": true, "बनाओ": true, "करो": true, "नया": true, "बना": true,
	"for": true, "ka": true, "ki": true, "ke": true, "of": true, "the": true,
	"liye": true, "lie": true, "लिए": true,
}

func isInvoiceFinalize(words []string) bool {
	joined := strings.Join(words, " ")

	// "bas"/"bus" is unambiguous on its own. Both spellings occur: बस is
	// often transcribed "bus" in Latin script.
	for _, w := range words {
		if w == "bas" || w == "bus" || w == "बस" || w == "final" {
			return true
		}
	}

	hasBill := strings.Contains(joined, "bill") || strings.Contains(joined, "invoice") ||
		strings.Contains(joined, "बिल")
	if !hasBill {
		return false
	}
	return strings.Contains(joined, "pakka") || strings.Contains(joined, "पक्का") ||
		strings.Contains(joined, "ho gaya") || strings.Contains(joined, "हो गया")
}

func parseInvoiceStart(words []string) (*InvoiceStart, bool) {
	hasInvoice := false
	for _, w := range words {
		if invoiceWords[w] {
			hasInvoice = true
			break
		}
	}
	if !hasInvoice {
		return nil, false
	}

	joined := strings.Join(words, " ")
	out := &InvoiceStart{}

	for _, cue := range []string{"cash", "walkin", "walk-in", "bina naam", "no name", "कैश"} {
		if strings.Contains(joined, cue) {
			out.Walkin = true
			break
		}
	}

	// A bill command often carries the first line in the same sentence:
	// "a new bill for Sham for 10 kgs of wheat at 20 rupees per kg".
	// The customer is read from the cue zone AFTER the bill word
	// ("...bill banao SHAM ke naam par..."); when nothing follows the bill
	// word the zone BEFORE it is the customer ("RAKESH ka bill banao").
	// Anything before the bill word while the customer follows it names the
	// item ("WHEAT ka bill banao Sham...").
	billPos := -1
	for i, w := range words {
		if invoiceWords[w] {
			billPos = i
			break
		}
	}
	nameStarted := false
	lineStart := -1
	for i, w := range words {
		if invoiceWords[w] {
			continue
		}
		if nameStarted && (w == "for" || w == "with" || w == "at" || w == "rate") {
			lineStart = i + 1
			break
		}
		if invoiceNoise[w] || fillerWords[w] || commandWords[w] {
			continue
		}
		if isUnitWord(w) {
			lineStart = i
			break
		}
		if isNumberWord(w) && i+1 < len(words) && (isUnitWord(words[i+1]) || isNumberWord(words[i+1])) {
			lineStart = i
			break
		}
		nameStarted = true
	}
	end := len(words)
	if lineStart >= 0 && billPos >= 0 && lineStart > billPos {
		end = lineStart
	}
	strip := func(ws []string) []string {
		var out []string
		for _, w := range ws {
			if invoiceNoise[w] || fillerWords[w] || commandWords[w] {
				continue
			}
			out = append(out, w)
		}
		return out
	}
	customer := ""
	itemHint := ""
	if billPos >= 0 {
		if after := strip(words[billPos+1 : end]); len(after) > 0 {
			customer = titleCase(strings.Join(after, " "))
			before := stripItemZone(words[:billPos])
			itemHint = titleCase(strings.Join(before, " "))
		} else if billPos > 0 {
			before := strip(words[:billPos])
			customer = titleCase(strings.Join(before, " "))
		}
	}
	out.CustomerName = customer
	if out.Walkin {
		// "cash" is the walk-in cue, never a customer name.
		out.CustomerName = ""
	}

	// Parse only the suffix after the customer. Parsing the whole sentence
	// would fold "Bill Sham" into the item name. When the line precedes the
	// bill word ("10 kilo wheat ka bill banao Sham"), parse only up to the
	// bill word so the customer never becomes the item.
	lineWords := words
	if lineStart >= 0 && billPos >= 0 && lineStart < billPos {
		lineWords = words[lineStart:billPos]
	} else if lineStart >= 0 {
		lineWords = words[lineStart:]
	}
	if lineStart >= 0 && lineStart < len(words) {
		if stock, ok := ParseStock(lineWords); ok {
			if stock.ItemName == "" && itemHint != "" {
				stock.ItemName = itemHint
			}
			out.Line = stock
		} else if itemHint != "" {
			out.Line = &StockDraft{ItemName: itemHint}
		}
	} else if itemHint != "" {
		out.Line = &StockDraft{ItemName: itemHint}
	}
	return out, true
}

// stripItemZone keeps only plausible item words: quantities, units and
// structural noise never name an item.
func stripItemZone(words []string) []string {
	var out []string
	for _, w := range words {
		if invoiceNoise[w] || fillerWords[w] || commandWords[w] || deleteNoise[w] {
			continue
		}
		if isUnitWord(w) || isNumberWord(w) || looksNumeric(w) {
			continue
		}
		out = append(out, w)
	}
	return out
}

// BillNoise reports words that carry no customer/item meaning in a bill
// command. The voice layer uses it to rescue a known customer name embedded
// in a longer head ("Wheat Sham Par" → Sham + Wheat).
func BillNoise(w string) bool {
	return invoiceNoise[w] || fillerWords[w] || commandWords[w] || deleteNoise[w] ||
		separatorWords[w] || nameNoise[w] || customerNounsContains(w)
}

func isNumberWord(word string) bool {
	if _, ok := literalNumber(word); ok {
		return true
	}
	if _, ok := numWords[word]; ok {
		return true
	}
	if _, ok := multiplierWords[word]; ok {
		return true
	}
	if _, ok := fractionWords[word]; ok {
		return true
	}
	return false
}

func isUnitWord(word string) bool {
	_, ok := units[word]
	return ok
}
