package nlu

import (
	"strconv"
	"testing"
)

func TestConfirmAndDeny(t *testing.T) {
	cases := map[string]Intent{
		"haan":           IntentConfirm,
		"haan save karo": IntentConfirm,
		"theek hai":      IntentConfirm,
		"yes":            IntentConfirm,
		"nahi":           IntentDeny,
		"nahi galat hai": IntentDeny,
		"cancel":         IntentCancel,
		"ruko":           IntentCancel,
		"हाँ":            IntentConfirm,
		"नहीं":           IntentDeny,
	}
	for input, want := range cases {
		if got := Parse(input).Intent; got != want {
			t.Errorf("%q: got %q, want %q", input, got, want)
		}
	}
}

func TestCustomerCreateLiteralPhone(t *testing.T) {
	p := Parse("add customer Rakesh Sharma phone 9876543210 MG road")
	if p.Intent != IntentCustomerCreate {
		t.Fatalf("intent: %q", p.Intent)
	}
	if p.Customer == nil {
		t.Fatal("nil customer")
	}
	if p.Customer.Phone != "9876543210" {
		t.Errorf("phone: %q", p.Customer.Phone)
	}
	if p.Customer.Name != "Rakesh Sharma" {
		t.Errorf("name: %q", p.Customer.Name)
	}
}

func TestCustomerCreateSpokenDigits(t *testing.T) {
	p := Parse("naya grahak Rakesh Sharma nau aath saat chhah paanch chaar teen do ek shunya")
	if p.Customer == nil {
		t.Fatal("nil customer")
	}
	if p.Customer.Phone != "9876543210" {
		t.Errorf("phone: %q", p.Customer.Phone)
	}
	if p.Customer.Name != "Rakesh Sharma" {
		t.Errorf("name: %q", p.Customer.Name)
	}
}

func TestCustomerCreateHindiDigits(t *testing.T) {
	p := Parse("नया ग्राहक राकेश शर्मा नौ आठ सात छह पाँच चार तीन दो एक शून्य")
	if p.Customer == nil {
		t.Fatal("nil customer")
	}
	if p.Customer.Phone != "9876543210" {
		t.Errorf("phone: %q", p.Customer.Phone)
	}
}

func TestPhoneWithCountryCode(t *testing.T) {
	p := Parse("add customer Sunita phone 919876543210")
	if p.Customer == nil || p.Customer.Phone != "9876543210" {
		t.Fatalf("phone: %+v", p.Customer)
	}
}

func TestAddressExtraction(t *testing.T) {
	p := Parse("add customer Mohan phone 9988776655 address MG road Bhopal")
	if p.Customer == nil {
		t.Fatal("nil customer")
	}
	if p.Customer.Address != "mg road bhopal" {
		t.Errorf("address: %q", p.Customer.Address)
	}
}

func TestUnknownIsNotGuessed(t *testing.T) {
	for _, s := range []string{"hello", ""} {
		if got := Parse(s).Intent; got != IntentUnknown {
			t.Errorf("%q: got %q, want unknown", s, got)
		}
	}
}

func TestInvoiceIntents(t *testing.T) {
	start := Parse("Rakesh Sharma ka bill banao")
	if start.Intent != IntentInvoiceStart || start.Invoice == nil || start.Invoice.CustomerName != "Rakesh Sharma" {
		t.Fatalf("start: %+v", start)
	}
	cash := Parse("cash bill")
	if cash.Intent != IntentInvoiceStart || cash.Invoice == nil || !cash.Invoice.Walkin {
		t.Fatalf("cash: %+v", cash)
	}
	fin := Parse("bas")
	if fin.Intent != IntentInvoiceFinalize {
		t.Fatalf("finalize: %q", fin.Intent)
	}
	fin2 := Parse("bill pakka karo")
	if fin2.Intent != IntentInvoiceFinalize {
		t.Fatalf("finalize2: %q", fin2.Intent)
	}
}

func TestBareStockAndSalesAreQueries(t *testing.T) {
	if p := Parse("kitna stock hai"); p.Intent != IntentStockQuery {
		t.Errorf("stock: %q", p.Intent)
	}
	if p := Parse("aaj ki sale"); p.Intent != IntentSalesQuery {
		t.Errorf("sales: %q", p.Intent)
	}
}

func TestCustomerCreateNaturalPhrasing(t *testing.T) {
	for _, input := range []string{
		"make a customer named Sham",
		"create a customer called Sham",
		"add Sham as a customer",
	} {
		p := Parse(input)
		if p.Intent != IntentCustomerCreate || p.Customer == nil {
			t.Fatalf("%q: intent=%q customer=%+v", input, p.Intent, p.Customer)
		}
		if p.Customer.Name != "Sham" {
			t.Errorf("%q: name=%q, want Sham", input, p.Customer.Name)
		}
	}
}

func TestNoteCreate(t *testing.T) {
	for input, want := range map[string]string{
		"add a note: prefers Monday delivery": "prefers Monday delivery",
		"note call before sending the order":  "call before sending the order",
		"likh do: pays by UPI on Friday":      "pays by UPI on Friday",
	} {
		p := Parse(input)
		if p.Intent != IntentNoteCreate {
			t.Fatalf("%q: intent=%q", input, p.Intent)
		}
		if p.Note != want {
			t.Errorf("%q: note=%q, want %q", input, p.Note, want)
		}
	}
}

func TestInvoiceStartSeparatesCustomerFromFirstLine(t *testing.T) {
	p := Parse("A new bill for Sham for 10 kgs of wheat at the rate of 20 rupees per kg.")
	if p.Intent != IntentInvoiceStart || p.Invoice == nil {
		t.Fatalf("intent: %+v", p)
	}
	if p.Invoice.CustomerName != "Sham" {
		t.Fatalf("customer = %q, want Sham", p.Invoice.CustomerName)
	}
	if p.Invoice.Line == nil {
		t.Fatalf("expected first line, got %+v", p.Invoice)
	}
	if p.Invoice.Line.ItemName != "Wheat" || p.Invoice.Line.Qty != 10 || p.Invoice.Line.Unit != "kg" || p.Invoice.Line.RatePaise != 2000 {
		t.Fatalf("line = %+v", *p.Invoice.Line)
	}
}

func TestInvoiceStartKeepsPlainCustomerName(t *testing.T) {
	p := Parse("Rakesh Sharma ka bill banao")
	if p.Intent != IntentInvoiceStart || p.Invoice == nil || p.Invoice.CustomerName != "Rakesh Sharma" || p.Invoice.Line != nil {
		t.Fatalf("invoice = %+v", p.Invoice)
	}
}

func TestFindPhoneGluesIndianGrouping(t *testing.T) {
	for _, words := range [][]string{
		{"98765", "43210"},
		{"9876,", "543210"},
		{"call", "98765", "43210"},
	} {
		got, _ := findPhone(words)
		if got != "9876543210" {
			t.Fatalf("%v -> %q", words, got)
		}
	}
	if got, _ := findPhone([]string{"200", "kilo", "9876543210"}); got != "9876543210" {
		t.Fatalf("qty prefix leaked: %q", got)
	}
}

func TestDevanagariCustomerCommand(t *testing.T) {
	p := Parse("एड कस्टमर श्याम 9876, 543210")
	if p.Intent != IntentCustomerCreate || p.Customer == nil {
		t.Fatalf("intent=%q customer=%+v", p.Intent, p.Customer)
	}
	if p.Customer.Phone != "9876543210" {
		t.Fatalf("phone = %q", p.Customer.Phone)
	}
	if p.Customer.Name != "श्याम" {
		t.Fatalf("name = %q", p.Customer.Name)
	}
}

func TestCustomerDeleteParsing(t *testing.T) {
	for in, want := range map[string]string{
		"Delete Shyam customer": "Shyam",
		"Shyam ko delete karo":  "Shyam",
		"remove customer Sham":  "Sham",
		"Shyam customer hatao":  "Shyam",
		"delete customer":       "",
	} {
		p := Parse(in)
		if p.Intent != IntentCustomerDelete || p.Delete == nil {
			t.Fatalf("%q: intent=%q delete=%+v", in, p.Intent, p.Delete)
		}
		if p.Delete.CustomerName != want {
			t.Fatalf("%q: customer = %q, want %q", in, p.Delete.CustomerName, want)
		}
	}
	if p := Parse("add customer Sham 9876543210"); p.Intent != IntentCustomerCreate {
		t.Fatalf("create misrouted: %q", p.Intent)
	}
	if p := Parse("Rakesh ka bill banao"); p.Intent != IntentInvoiceStart {
		t.Fatalf("invoice misrouted: %q", p.Intent)
	}
}

func TestFinalizeAndVoidIntents(t *testing.T) {
	finalize := []string{"bas", "bus", "bus hai", "bas, bill pakka"}
	for _, in := range finalize {
		if p := Parse(in); p.Intent != IntentInvoiceFinalize {
			t.Errorf("%q: got %q, want invoice.finalize", in, p.Intent)
		}
	}
	for in, want := range map[string]string{
		"void Sham's bill":   "Sham",
		"Sham ka bill hatao": "Sham",
		"delete bill":        "",
	} {
		p := Parse(in)
		if p.Intent != IntentInvoiceVoid || p.InvVoid == nil {
			t.Fatalf("%q: intent=%q void=%+v", in, p.Intent, p.InvVoid)
		}
		if p.InvVoid.CustomerName != want {
			t.Fatalf("%q: customer = %q, want %q", in, p.InvVoid.CustomerName, want)
		}
	}
	if p := Parse("cancel bill"); p.Intent != IntentCancel {
		t.Fatalf("cancel bill: got %q, want cancel (abandons draft)", p.Intent)
	}
}

func TestPaymentVoidParsing(t *testing.T) {
	p := Parse("void Sham's 500 payment")
	if p.Intent != IntentPaymentVoid || p.PayVoid == nil {
		t.Fatalf("intent=%q void=%+v", p.Intent, p.PayVoid)
	}
	if p.PayVoid.CustomerName != "Sham" {
		t.Fatalf("customer = %q", p.PayVoid.CustomerName)
	}
	if p.PayVoid.AmountPaise != 50000 {
		t.Fatalf("amount = %d", p.PayVoid.AmountPaise)
	}
	if q := Parse("Sham ne 500 jama kiye"); q.Intent != IntentPaymentRecord {
		t.Fatalf("payment misrouted: %q", q.Intent)
	}
}

func TestItemDeleteParsing(t *testing.T) {
	for in, want := range map[string]string{
		"delete wheat from stock": "Wheat",
		"remove item chawal":      "Chawal",
		"hatao maal gehu":         "Gehu",
	} {
		p := Parse(in)
		if p.Intent != IntentItemDelete || p.ItemDel == nil {
			t.Fatalf("%q: intent=%q item=%+v", in, p.Intent, p.ItemDel)
		}
		if p.ItemDel.ItemName != want {
			t.Fatalf("%q: item = %q, want %q", in, p.ItemDel.ItemName, want)
		}
	}
	// Bare names stay customer deletes; the voice layer falls back to items.
	if p := Parse("delete wheat"); p.Intent != IntentCustomerDelete {
		t.Fatalf("bare delete misrouted: %q", p.Intent)
	}
	// Quantities stay stock adjustments.
	if p := Parse("remove 10 kg wheat"); p.Intent != IntentStockAdd && p.Intent != IntentStockAdjust {
		t.Fatalf("qty delete misrouted: %q", p.Intent)
	}
}

func TestStockNameWithoutQuantity(t *testing.T) {
	for in, want := range map[string]string{
		"create a stock of wheat": "Wheat",
		"create the wheat stock":  "Wheat",
		"add stock":               "",
	} {
		p := Parse(in)
		if p.Intent != IntentStockAdd || p.Stock == nil {
			t.Fatalf("%q: intent=%q stock=%+v", in, p.Intent, p.Stock)
		}
		if p.Stock.ItemName != want {
			t.Fatalf("%q: item = %q, want %q", in, p.Stock.ItemName, want)
		}
		if p.Stock.QtyBase != 0 {
			t.Fatalf("%q: qty should be missing, got %v", in, p.Stock.QtyBase)
		}
	}
	// Quantity sentences still parse with quantity, and customers are
	// untouched by the stock-noun rule.
	if p := Parse("remove 10 kg wheat"); p.Stock == nil || p.Stock.ItemName != "Wheat" {
		t.Fatalf("qty stock: %+v", p.Stock)
	}
	if p := Parse("add customer Sham 9876543210"); p.Intent != IntentCustomerCreate {
		t.Fatalf("customer misrouted: %q", p.Intent)
	}
}

func TestBillCueZones(t *testing.T) {
	for in, want := range map[string][3]string{
		// The item may come before the bill word and the customer after it.
		"wheat ka bill banao sham ke naam par bees kilo": {"Sham", "Wheat", "20"},
		"10 kilo wheat ka bill banao sham ke naam par":   {"Sham", "Wheat", "10"},
		"bill for sham 10 kg wheat at 20 rupees per kg":  {"Sham", "Wheat", "10"},
		"rakesh ka bill banao":                           {"Rakesh", "", "0"},
		"rakesh ka bill banao 10 kilo":                   {"Rakesh", "", "10"},
		"make a bill for ramesh":                         {"Ramesh", "", "0"},
		"sham ka bill banao":                             {"Sham", "", "0"},
		"cash bill":                                      {"", "", "0"},
	} {
		p := Parse(in)
		if p.Intent != IntentInvoiceStart || p.Invoice == nil {
			t.Fatalf("%q: intent=%q", in, p.Intent)
		}
		got := [3]string{p.Invoice.CustomerName, "", "0"}
		if p.Invoice.Line != nil {
			got[1] = p.Invoice.Line.ItemName
			if p.Invoice.Line.QtyBase > 0 {
				got[2] = strconv.FormatFloat(p.Invoice.Line.QtyBase, 'f', -1, 64)
			}
		}
		if got != want {
			t.Fatalf("%q: got %+v, want %+v", in, got, want)
		}
	}
}

func TestBillFullSentenceWithPrice(t *testing.T) {
	p := Parse("Make a bill for Sham for 20 kg of wheat at the price of 40 rupees per kg.")
	if p.Intent != IntentInvoiceStart || p.Invoice == nil {
		t.Fatalf("intent=%q invoice=%+v", p.Intent, p.Invoice)
	}
	if p.Invoice.CustomerName != "Sham" {
		t.Fatalf("customer = %q", p.Invoice.CustomerName)
	}
	if p.Invoice.Line == nil {
		t.Fatal("line is nil")
	}
	l := p.Invoice.Line
	if l.ItemName != "Wheat" || l.QtyBase != 20 || l.Unit != "kg" {
		t.Fatalf("line = %+v", l)
	}
	if l.AmountMode != "rate" || l.RatePaise != 4000 {
		t.Fatalf("price = mode %q rate %d", l.AmountMode, l.RatePaise)
	}
}

func TestStockGluedAndBareMultipliers(t *testing.T) {
	p := Parse("make wheat stock of 100kg")
	if p.Intent != IntentStockAdd || p.Stock == nil || p.Stock.ItemName != "Wheat" || p.Stock.QtyBase != 100 {
		t.Fatalf("glued qty: intent=%q stock=%+v", p.Intent, p.Stock)
	}
	p = Parse("make the wheat stock hundred kilograms with a cost price of 10 rupees per kilogram")
	if p.Intent != IntentStockAdd || p.Stock == nil || p.Stock.ItemName != "Wheat" || p.Stock.QtyBase != 100 {
		t.Fatalf("bare multiplier: intent=%q stock=%+v", p.Intent, p.Stock)
	}
	p = Parse("गेहूं का stock बनाओ दस किलो वह भी दस रुपए प्रति किलो के हिसाब से")
	if p.Intent != IntentStockAdd || p.Stock == nil || p.Stock.ItemName != "गेहूं" || p.Stock.QtyBase != 10 {
		t.Fatalf("hindi leftovers: intent=%q stock=%+v", p.Intent, p.Stock)
	}
	if p := Parse("add customer Sham 9876543210"); p.Intent != IntentCustomerCreate {
		t.Fatalf("customer misrouted: %q", p.Intent)
	}
}

func TestPhoneDigitRuns(t *testing.T) {
	for in, want := range map[string]string{
		"98765 43210":          "9876543210",
		"9876, 543210":         "9876543210",
		"nine eight seven":     "987",
		"call 98765 43210 now": "9876543210",
		"no phone":             "",
		"skip":                 "",
		"ruko":                 "",
	} {
		if got := PhoneDigitRuns(in); got != want {
			t.Fatalf("%q -> %q, want %q", in, got, want)
		}
	}
}
