package match

import "testing"

func TestPhoneticClose(t *testing.T) {
	close := [][2]string{
		{"Shyam", "Sham"}, {"Shyam", "श्याम"}, {"Shyam", "Shyama"},
		{"gehu", "gehun"}, {"gehu", "gheeun"}, {"Gehu", "गेहूँ"},
		{"chawal", "chaval"},
	}
	for _, pair := range close {
		if !PhoneticClose(pair[0], pair[1]) {
			t.Fatalf("%q and %q should be phonetically close", pair[0], pair[1])
		}
	}

	far := [][2]string{{"Om", "Ram"}, {"Shyam", "Ramesh"}, {"tel", "dal"}}
	for _, pair := range far {
		if PhoneticClose(pair[0], pair[1]) {
			t.Fatalf("%q and %q must not match", pair[0], pair[1])
		}
	}
}

func TestRankNeverPicksAmbiguity(t *testing.T) {
	names := []string{"Shyam", "Sham", "Shyama", "Ramesh"}

	// An exact match is unambiguous.
	got := Rank(names, "Shyam", 5)
	if len(got) == 0 || got[0].Name != "Shyam" || got[0].Tier != 1 {
		t.Fatalf("exact match not first: %+v", got)
	}

	// A phonetic query returns several candidates and does not pick one.
	got = Rank(names, "Sham", 5)
	if len(got) < 2 {
		t.Fatalf("expected several candidates, got %+v", got)
	}
	seen := map[string]bool{}
	for _, c := range got {
		seen[c.Name] = true
	}
	if !seen["Shyam"] {
		t.Fatalf("phonetic candidate Shyam missing: %+v", got)
	}

	// The noisy query still finds the item vocabulary.
	items := []string{"gehu", "chawal", "tel"}
	got = Rank(items, "gheeun", 5)
	if len(got) == 0 || got[0].Name != "gehu" {
		t.Fatalf("gheeun should rank gehu first: %+v", got)
	}
}

func TestRankLimit(t *testing.T) {
	names := []string{"a1", "a2", "a3", "a4", "a5", "a6", "a7"}
	if got := Rank(names, "a", 5); len(got) != 5 {
		t.Fatalf("limit not applied: %d", len(got))
	}
	if got := Rank(names, "", 5); got != nil {
		t.Fatalf("empty query should return nothing: %+v", got)
	}
}

func TestLevenshtein(t *testing.T) {
	if Levenshtein("kitten", "sitting") != 3 {
		t.Fatal("levenshtein broken")
	}
	if Levenshtein("", "abc") != 3 {
		t.Fatal("empty prefix broken")
	}
}
