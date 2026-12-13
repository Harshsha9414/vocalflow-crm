package validate

import "testing"

func TestName(t *testing.T) {
	got, err := Name("  Sharma   Hardware ")
	if err != nil || got != "Sharma Hardware" {
		t.Fatalf("Name = (%q,%v)", got, err)
	}
	if _, err := Name("   "); err == nil {
		t.Fatal("empty name accepted")
	}
	if _, err := Name("bad\x00name"); err == nil {
		t.Fatal("control characters accepted")
	}
}

func TestPhone(t *testing.T) {
	if got, err := Phone("9876543210"); err != nil || got != "9876543210" {
		t.Fatalf("Phone = (%q,%v)", got, err)
	}
	if _, err := Phone("12345"); err == nil {
		t.Fatal("short phone accepted")
	}
	if got, err := Phone(""); err != nil || got != "" {
		t.Fatalf("empty phone = (%q,%v)", got, err)
	}
}

func TestGSTIN(t *testing.T) {
	if got, err := GSTIN("23abcde1234f1z5"); err != nil || got != "23ABCDE1234F1Z5" {
		t.Fatalf("GSTIN = (%q,%v)", got, err)
	}
	if _, err := GSTIN("not-a-gstin"); err == nil {
		t.Fatal("invalid GSTIN accepted")
	}
}

func TestStateCode(t *testing.T) {
	if got, err := StateCode("23"); err != nil || got != "23" {
		t.Fatalf("StateCode = (%q,%v)", got, err)
	}
	if _, err := StateCode("2"); err == nil {
		t.Fatal("one-digit state accepted")
	}
}
