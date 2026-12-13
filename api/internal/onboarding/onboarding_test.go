package onboarding

import (
	"context"
	"errors"
	"strings"
	"testing"

	"vocalflow/api/internal/models"
)

func TestNext(t *testing.T) {
	cases := []struct {
		name     string
		business *models.Business
		want     Step
	}{
		{"no business", nil, StepLanguage},
		{"language missing", &models.Business{}, StepLanguage},
		{"language set", &models.Business{UILanguage: "hi"}, StepCompanyName},
		{"name set", &models.Business{UILanguage: "hi", Name: "Sharma Hardware"}, StepIndustry},
		{"industry set", &models.Business{UILanguage: "hi", Name: "Sharma Hardware", Industry: "hardware"}, StepUPI},
		{
			"upi deferred",
			&models.Business{UILanguage: "hi", Name: "Sharma Hardware", Industry: "hardware", UPIDeferred: true},
			StepDone,
		},
		{
			"complete",
			&models.Business{UILanguage: "hi", Name: "Sharma Hardware", Industry: "hardware", UPIID: "sharma@okaxis"},
			StepDone,
		},
	}
	for _, c := range cases {
		if got := Next(c.business); got != c.want {
			t.Errorf("%s: Next() = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestParseLanguage(t *testing.T) {
	cases := []struct {
		text string
		want string
		ok   bool
	}{
		{"English", "en", true},
		{"english please", "en", true},
		{"अंग्रेज़ी", "en", true},
		{"अंग्रेजी", "en", true},
		{"Hindi", "hi", true},
		{"हिंदी", "hi", true},
		{"हिन्दी", "hi", true},
		{"Hinglish", "hinglish", true},
		{"Hindi English mix", "hinglish", true},
		{"हिंदी और English", "hinglish", true},
		{"I don't know", "", false},
	}
	for _, c := range cases {
		got, ok := ParseLanguage(c.text)
		if got != c.want || ok != c.ok {
			t.Errorf("ParseLanguage(%q) = (%q,%v), want (%q,%v)", c.text, got, ok, c.want, c.ok)
		}
	}
}

func TestMatchIndustry(t *testing.T) {
	cases := []struct {
		text string
		want string
		ok   bool
	}{
		{"hardware", "hardware", true},
		{"I sell hardware", "hardware", true},
		{"kirana", "kirana", true},
		{"किराना", "kirana", true},
		{"kapde", "garments", true},
		{"dawai", "medical", true},
		{"something else", "other", true},
		{"rocket science", "", false},
	}
	for _, c := range cases {
		got, ok := MatchIndustry(c.text)
		if got != c.want || ok != c.ok {
			t.Errorf("MatchIndustry(%q) = (%q,%v), want (%q,%v)", c.text, got, ok, c.want, c.ok)
		}
	}
}

func TestNormalizeUPI(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"sharma at okaxis", "sharma@okaxis"},
		{"sharma at the rate of okaxis", "sharma@okaxis"},
		{"sharma dot one at okhdfcbank", "sharma.one@okhdfcbank"},
		{"s h a r m a at o k a x i s", "sharma@okaxis"},
		{"my UPI ID is sharma@okaxis", "sharma@okaxis"},
		{"mera upi id sharma at okaxis", "sharma@okaxis"},
		{"sharma at okaxis please", "sharma@okaxis"},
		{"sharma at okaxis hai", "sharma@okaxis"},
		{"no atsign", ""},
		{"sharma at 12", ""},
		{"", ""},
	}
	for _, c := range cases {
		if got := NormalizeUPI(c.in); got != c.want {
			t.Errorf("NormalizeUPI(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestCleanName(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"Sharma Hardware", "Sharma Hardware", true},
		{"my shop name is Sharma Hardware", "Sharma Hardware", true},
		{"mera dukaan ka naam Sharma Hardware hai", "Sharma Hardware", true},
		{"the name is ABC Traders", "ABC Traders", true},
		{"मेरी दुकान का नाम शर्मा हार्डवेयर है", "शर्मा हार्डवेयर", true},
		{"Shop No. 5", "Shop No. 5", true},
		{"   ", "", false},
	}
	for _, c := range cases {
		got, ok := CleanName(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("CleanName(%q) = (%q,%v), want (%q,%v)", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestValidateName(t *testing.T) {
	if _, ok := ValidateName(strings.Repeat("a", 120)); !ok {
		t.Fatal("120-character name should be valid")
	}
	if _, ok := ValidateName(strings.Repeat("a", 121)); ok {
		t.Fatal("121-character name should be invalid")
	}
	if _, ok := ValidateName("bad\x00name"); ok {
		t.Fatal("control characters should be invalid")
	}
	if got, ok := ValidateName("  Sharma   Hardware  "); !ok || got != "Sharma Hardware" {
		t.Fatalf("ValidateName collapsed whitespace wrong: %q %v", got, ok)
	}
}

func TestDefaultBusinessName(t *testing.T) {
	if got := DefaultBusinessName("Rakesh Sharma"); got != "Rakesh Sharma's Shop" {
		t.Errorf("DefaultBusinessName = %q", got)
	}
	if got := DefaultBusinessName(""); got != "My Shop" {
		t.Errorf("DefaultBusinessName empty = %q", got)
	}
	long := strings.Repeat("a", 200)
	got := DefaultBusinessName(long)
	if len([]rune(got)) > 120 {
		t.Errorf("default name too long: %d", len([]rune(got)))
	}
}

type fakeExtractor struct {
	value string
	conf  float64
	err   error
	calls int
}

func (f *fakeExtractor) ExtractOnboarding(_ context.Context, _, _, _ string) (string, float64, error) {
	f.calls++
	return f.value, f.conf, f.err
}

func TestInterpretUsesLLMForName(t *testing.T) {
	f := &fakeExtractor{value: " Sharma Hardware ", conf: 0.92}
	s := NewService(f)
	got := s.Interpret(context.Background(), StepCompanyName, "mera dukaan ka naam sharma hardware hai", "hinglish")
	if !got.Valid || got.Value != "Sharma Hardware" || got.Source != SourceLLM {
		t.Fatalf("unexpected answer: %+v", got)
	}
	if f.calls != 1 {
		t.Fatalf("extractor calls = %d, want 1", f.calls)
	}
}

func TestInterpretFallsBackWhenLLMFails(t *testing.T) {
	s := NewService(&fakeExtractor{err: errors.New("timeout")})
	got := s.Interpret(context.Background(), StepIndustry, "hardware ka kaam", "hinglish")
	if !got.Valid || got.Value != "hardware" || got.Source != SourceFallback {
		t.Fatalf("unexpected answer: %+v", got)
	}
}

func TestInterpretFallsBackWhenLLMIsInvalid(t *testing.T) {
	s := NewService(&fakeExtractor{value: "spaceships"})
	got := s.Interpret(context.Background(), StepIndustry, "kirana", "hi")
	if !got.Valid || got.Value != "kirana" || got.Source != SourceFallback {
		t.Fatalf("unexpected answer: %+v", got)
	}
}

func TestInterpretUPINeverUsesTheLLM(t *testing.T) {
	f := &fakeExtractor{value: "wrong@wrong"}
	s := NewService(f)
	got := s.Interpret(context.Background(), StepUPI, "sharma at okaxis", "en")
	if !got.Valid || got.Value != "sharma@okaxis" || got.Source != SourceDeterministic {
		t.Fatalf("unexpected answer: %+v", got)
	}
	if f.calls != 0 {
		t.Fatalf("UPI must not call the LLM, calls = %d", f.calls)
	}
}

func TestInterpretNormalisesLanguageAliases(t *testing.T) {
	s := NewService(&fakeExtractor{value: "English", conf: 0.9})
	got := s.Interpret(context.Background(), StepLanguage, "pehli wali", "hi")
	if !got.Valid || got.Value != "en" || got.Source != SourceLLM {
		t.Fatalf("unexpected answer: %+v", got)
	}
}

func TestInterpretEmptyTranscript(t *testing.T) {
	got := NewService(&fakeExtractor{}).Interpret(context.Background(), StepCompanyName, "   ", "en")
	if got.Valid || got.Reason != ReasonEmpty {
		t.Fatalf("unexpected answer: %+v", got)
	}
}
