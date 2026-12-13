package main

import (
	"math"
	"testing"
)

func TestExtractNumbers(t *testing.T) {
	cases := []struct {
		text string
		want []float64
	}{
		{"bees packet biscuits tees rupaye packet", []float64{20, 30}},
		{"dedh kilo gehu", []float64{1.5}},
		{"sawa sau kilo chawal", []float64{125}},
		{"dhai sau rupaye ka tel, paune do kilo", []float64{250, 1.75}},
		{"pandrah hazaar diye", []float64{15000}},
		{"ek sau barah rupaye kilo", []float64{112}},
		{"do darjan sabun chhabbis rupaye piece", []float64{2, 26}},
		{"दो सौ पचास किलो", []float64{250}},
		{"1.5 kg wheat", []float64{1.5}},
	}
	for _, c := range cases {
		got := extractNumbers(c.text)
		if len(got) != len(c.want) {
			t.Fatalf("%q: got %v, want %v", c.text, got, c.want)
		}
		for i := range got {
			if math.Abs(got[i]-c.want[i]) > 0.0001 {
				t.Fatalf("%q: got %v, want %v", c.text, got, c.want)
			}
		}
	}
}

func TestHasVariant(t *testing.T) {
	cases := []struct {
		transcript, want string
		ok               bool
	}{
		{"sham ka bill banao", "Shyam", true},
		{"श्याम का बिल", "Shyam", true},
		{"ramesh ke liye", "Ramesh", true},
		{"gehun kitna hai", "gehu", true},
		{"गेहूं का भाव", "gehu", true},
		{"cash customer", "walkin", true},
		{"poora paisa de diya", "full", true},
		{"aaj ki sale", "today", true},
		{"kal ki sale", "yesterday", true},
		{"imran ka bill", "Ramesh", false},
	}
	for _, c := range cases {
		if got := hasVariant(c.transcript, c.want); got != c.ok {
			t.Fatalf("hasVariant(%q, %q) = %v, want %v", c.transcript, c.want, got, c.ok)
		}
	}
}

func TestScoreClip(t *testing.T) {
	expect := map[string]any{
		"tool":     "create_bill_draft",
		"customer": "Shyam",
		"items": []any{
			map[string]any{"item": "biscuits", "qty": float64(20), "unit": "packet", "rate_paise": float64(3000)},
		},
	}

	good := scoreClip("Sham ka bill banao, bees packet biscuits, tees rupaye packet", expect)
	if !good.AllHit() {
		t.Fatalf("expected all checks to pass: %+v", good.Checks)
	}
	if good.NamesHit != 2 || good.NumbersHit != 2 {
		t.Fatalf("names %d numbers %d, want 2 and 2", good.NamesHit, good.NumbersHit)
	}

	bad := scoreClip("Ramesh ka bill, das packet biscuits, chalis rupaye packet", expect)
	if bad.AllHit() {
		t.Fatalf("wrong customer and numbers should fail: %+v", bad.Checks)
	}
}

func TestScoreClipTags(t *testing.T) {
	sc := scoreClip("Sunita ne poora paisa de diya", map[string]any{
		"tool":         "record_payment",
		"customer":     "Sunita",
		"full_balance": true,
	})
	if !sc.AllHit() {
		t.Fatalf("expected tags to pass: %+v", sc.Checks)
	}
}
