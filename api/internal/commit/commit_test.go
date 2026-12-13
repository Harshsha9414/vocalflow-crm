package commit

import (
	"testing"

	"vocalflow/api/internal/brain"
	"vocalflow/api/internal/models"
)

func TestBuildWalkthroughBill(t *testing.T) {
	inv, movs, debit, err := Build(brain.CommitRequest{
		CustomerName: "Shyam",
		Lines: []brain.CommitLine{{
			ItemID: "64b7f0c2a1b2c3d4e5f60101", ItemName: "biscuits", Qty: 20, Unit: "packet",
			Mode: "rate", RatePaise: 3000,
		}},
	}, models.CustomerSnapshot{Name: "Shyam"}, Config{}, "key-1")
	if err != nil {
		t.Fatal(err)
	}

	// 20 packets at ₹30 is ₹600, and nothing else may change it.
	if inv.TotalPaise != 60000 {
		t.Fatalf("total = %d, want 60000", inv.TotalPaise)
	}
	if len(inv.Lines) != 1 || inv.Lines[0].Qty != 20 || inv.Lines[0].RatePaise != 3000 {
		t.Fatalf("line mapping wrong: %+v", inv.Lines)
	}
	if len(movs) != 1 || movs[0].QtyDelta != -20 {
		t.Fatalf("stock movement wrong: %+v", movs)
	}
	if debit.AmountPaise != 60000 || debit.ReferenceID != inv.ID {
		t.Fatalf("ledger debit wrong: %+v", debit)
	}
	if inv.IdempotencyKey != "key-1" {
		t.Fatalf("idempotency key = %q", inv.IdempotencyKey)
	}
	if inv.CustomerSnapshot.Name != "Shyam" {
		t.Fatalf("snapshot lost: %+v", inv.CustomerSnapshot)
	}
}

func TestBuildIntraStateSplitsCGSTAndSGST(t *testing.T) {
	inv, _, _, err := Build(brain.CommitRequest{
		Lines: []brain.CommitLine{{
			ItemName: "biscuits", Qty: 1, Unit: "packet",
			Mode: "rate", RatePaise: 10000, GSTRateBP: 500,
		}},
	}, models.CustomerSnapshot{}, Config{GSTEnabled: true, IntraState: true}, "gst-intra")
	if err != nil {
		t.Fatal(err)
	}
	if inv.CGSTPaise <= 0 || inv.SGSTPaise <= 0 || inv.IGSTPaise != 0 {
		t.Fatalf("intra split wrong: cgst=%d sgst=%d igst=%d",
			inv.CGSTPaise, inv.SGSTPaise, inv.IGSTPaise)
	}
	if inv.CGSTPaise+inv.SGSTPaise != inv.TaxPaise {
		t.Fatalf("cgst+sgst = %d, tax = %d", inv.CGSTPaise+inv.SGSTPaise, inv.TaxPaise)
	}
}

func TestBuildInterStateUsesIGST(t *testing.T) {
	inv, _, _, err := Build(brain.CommitRequest{
		Lines: []brain.CommitLine{{
			ItemName: "biscuits", Qty: 1, Unit: "packet",
			Mode: "rate", RatePaise: 10000, GSTRateBP: 500,
		}},
	}, models.CustomerSnapshot{}, Config{GSTEnabled: true, IntraState: false}, "gst-inter")
	if err != nil {
		t.Fatal(err)
	}
	if inv.IGSTPaise <= 0 || inv.CGSTPaise != 0 || inv.SGSTPaise != 0 {
		t.Fatalf("inter split wrong: cgst=%d sgst=%d igst=%d",
			inv.CGSTPaise, inv.SGSTPaise, inv.IGSTPaise)
	}
}

func TestBuildMultiItem(t *testing.T) {
	inv, _, _, err := Build(brain.CommitRequest{
		Lines: []brain.CommitLine{
			{ItemName: "chawal", Qty: 5, Unit: "kg", Mode: "rate", RatePaise: 4000},
			{ItemName: "tel", Qty: 2, Unit: "litre", Mode: "rate", RatePaise: 25000},
			{ItemName: "biscuits", Qty: 3, Unit: "packet", Mode: "rate", RatePaise: 2000},
		},
	}, models.CustomerSnapshot{Name: "Ramesh"}, Config{}, "key-2")
	if err != nil {
		t.Fatal(err)
	}
	// 200 + 500 + 60 = 760
	if inv.TotalPaise != 76000 {
		t.Fatalf("total = %d, want 76000", inv.TotalPaise)
	}
}

func TestBuildTotalMode(t *testing.T) {
	inv, _, _, err := Build(brain.CommitRequest{
		Lines: []brain.CommitLine{{ItemName: "tel", Qty: 2, Unit: "litre", Mode: "total", TotalPaise: 25000}},
	}, models.CustomerSnapshot{}, Config{}, "key-3")
	if err != nil {
		t.Fatal(err)
	}
	if inv.TotalPaise != 25000 {
		t.Fatalf("total = %d, want 25000", inv.TotalPaise)
	}
}

func TestBuildRejectsMissingUnit(t *testing.T) {
	if _, _, _, err := Build(brain.CommitRequest{
		Lines: []brain.CommitLine{{ItemName: "tel", Qty: 2, Mode: "rate", RatePaise: 25000}},
	}, models.CustomerSnapshot{}, Config{}, "k"); err == nil {
		t.Fatal("a line without a unit must be rejected")
	}
}

func TestBuildRejectsEmpty(t *testing.T) {
	if _, _, _, err := Build(brain.CommitRequest{}, models.CustomerSnapshot{}, Config{}, "k"); err == nil {
		t.Fatal("an empty bill must be rejected")
	}
}
