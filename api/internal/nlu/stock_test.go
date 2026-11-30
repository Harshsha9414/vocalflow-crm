package nlu

import "testing"

func TestStockQuantityAndUnit(t *testing.T) {
	cases := []struct {
		in      string
		qty     float64
		unit    string
		qtyBase float64
		item    string
	}{
		{"add stock 500 kilo gehu", 500, "kg", 500, "Gehu"},
		{"500 kilo gehu aaya", 500, "kg", 500, "Gehu"},
		{"das kilo chawal", 10, "kg", 10, "Chawal"},
		{"dedh quintal gehu", 1.5, "kg", 150, "Gehu"},
		{"do dozen sabun", 2, "piece", 24, "Sabun"},
		{"2 bori chawal", 2, "bori", 2, "Chawal"},
	}
	for _, c := range cases {
		p := Parse(c.in)
		if p.Stock == nil {
			t.Errorf("%q: no stock draft", c.in)
			continue
		}
		if p.Stock.Qty != c.qty || p.Stock.Unit != c.unit || p.Stock.QtyBase != c.qtyBase || p.Stock.ItemName != c.item {
			t.Errorf("%q: got qty=%v unit=%q base=%v item=%q", c.in,
				p.Stock.Qty, p.Stock.Unit, p.Stock.QtyBase, p.Stock.ItemName)
		}
	}
}

func TestStockAmountModes(t *testing.T) {
	rate := Parse("500 kilo gehu 40 rupaye per kilo")
	if rate.Stock == nil || rate.Stock.AmountMode != "rate" || rate.Stock.RatePaise != 4000 {
		t.Fatalf("rate mode: %+v", rate.Stock)
	}
	total := Parse("500 kilo gehu total 40 rupaye")
	if total.Stock == nil || total.Stock.AmountMode != "total" || total.Stock.TotalPaise != 4000 {
		t.Fatalf("total mode: %+v", total.Stock)
	}
	ambiguous := Parse("500 kilo gehu 40 rupaye")
	if ambiguous.Stock == nil || ambiguous.Stock.AmountMode != "" {
		t.Fatalf("expected ambiguous mode, got %+v", ambiguous.Stock)
	}
}

func TestStockAdjustment(t *testing.T) {
	p := Parse("das kilo gehu kharab ho gaya")
	if p.Intent != IntentStockAdjust {
		t.Fatalf("intent: %q", p.Intent)
	}
	if p.Stock == nil || p.Stock.Qty != 10 {
		t.Fatalf("stock: %+v", p.Stock)
	}
}

func TestStockOpeningFlag(t *testing.T) {
	p := Parse("500 kilo gehu opening stock")
	if p.Stock == nil || !p.Stock.Opening {
		t.Fatalf("expected opening flag: %+v", p.Stock)
	}
}

func TestCustomerIsNotStock(t *testing.T) {
	p := Parse("add customer Rakesh Sharma phone 9876543210")
	if p.Intent != IntentCustomerCreate {
		t.Fatalf("intent: %q", p.Intent)
	}
}

func TestHindiQuantityWords(t *testing.T) {
	p := Parse("do sau pachaas kilo gehu")
	if p.Stock == nil || p.Stock.Qty != 250 {
		t.Fatalf("got %+v", p.Stock)
	}
	p = Parse("paune do kilo chawal")
	if p.Stock == nil || p.Stock.Qty != 1.75 {
		t.Fatalf("paune do: %+v", p.Stock)
	}
	p = Parse("sava sau kilo gehu")
	if p.Stock == nil || p.Stock.Qty != 125 {
		t.Fatalf("sava sau: %+v", p.Stock)
	}
}

func TestEnglishFillerDoesNotBecomeItem(t *testing.T) {
	p := Parse("add stock 200 kilos of wheat at 30 rupees per kilo")
	if p.Stock == nil || p.Stock.ItemName != "Wheat" {
		t.Fatalf("item: %+v", p.Stock)
	}
}

func TestGSTRateCue(t *testing.T) {
	p := Parse("add stock 10 kilo chawal 40 rupaye per kilo gst 5 percent")
	if p.Stock == nil || p.Stock.GSTRateBP != 500 {
		t.Fatalf("gst: %+v", p.Stock)
	}
}

func TestGSTWordsDoNotBecomeItemName(t *testing.T) {
	p := Parse("add stock 100 kilo chawal 40 rupaye per kilo gst 5 percent")
	if p.Stock == nil || p.Stock.ItemName != "Chawal" {
		t.Fatalf("item: %+v", p.Stock)
	}
	if p.Stock.GSTRateBP != 500 {
		t.Fatalf("gst: %d", p.Stock.GSTRateBP)
	}
}

func TestStockProductNameExcludesCommandAndPriceWords(t *testing.T) {
	// "stalk" here is Deepgram's mishearing of "stock" ("create a wheat
	// stock"). In a shop catalogue a stalk is not a product, so the
	// operation word is stripped and the product is Wheat.
	p := Parse("Create a wheat stalk for 200 kgs with the... At a cost price of 20 rupees per kg.")
	if p.Intent != IntentStockAdd || p.Stock == nil {
		t.Fatalf("intent=%q stock=%+v", p.Intent, p.Stock)
	}
	if p.Stock.ItemName != "Wheat" {
		t.Fatalf("item = %q, want Wheat", p.Stock.ItemName)
	}
	if p.Stock.Qty != 200 || p.Stock.Unit != "kg" || p.Stock.RatePaise != 2000 || p.Stock.AmountMode != "rate" {
		t.Fatalf("stock = %+v", p.Stock)
	}
}

func TestStockHindiRawParsesWithoutRefine(t *testing.T) {
	p := Parse("अरे गेहूँ add करो stock में 200 किलो")
	if p.Intent != IntentStockAdd || p.Stock == nil {
		t.Fatalf("intent=%q stock=%+v", p.Intent, p.Stock)
	}
	if p.Stock.Qty != 200 || p.Stock.Unit != "kg" {
		t.Fatalf("qty/unit = %v %q", p.Stock.Qty, p.Stock.Unit)
	}
	if p.Stock.ItemName != "गेहूँ" {
		t.Fatalf("item = %q, want गेहूँ", p.Stock.ItemName)
	}
}

func TestStockNameExcludesToPostposition(t *testing.T) {
	p := Parse("Add 200 kg of Gheeun to stock")
	if p.Intent != IntentStockAdd || p.Stock == nil {
		t.Fatalf("intent=%q stock=%+v", p.Intent, p.Stock)
	}
	if p.Stock.ItemName != "Gheeun" {
		t.Fatalf("item = %q, want Gheeun", p.Stock.ItemName)
	}
}

func TestCreateWheatStockIsCommandNotQuery(t *testing.T) {
	p := Parse("Create a wheat stock for 200 kgs at 20 rupees per kg")
	if p.Intent != IntentStockAdd || p.Stock == nil {
		t.Fatalf("intent=%q stock=%+v", p.Intent, p.Stock)
	}
	if p.Stock.ItemName != "Wheat" || p.Stock.Qty != 200 || p.Stock.RatePaise != 2000 {
		t.Fatalf("stock=%+v", p.Stock)
	}
}
