package httpapi

import (
	"testing"

	"vocalflow/api/internal/models"
)

func TestOnboardingSteps(t *testing.T) {
	cases := []struct {
		name     string
		business *models.Business
		want     string
		required bool
	}{
		{"no business", nil, "language", true},
		{"language missing", &models.Business{}, "language", true},
		{"language set", &models.Business{UILanguage: "hi"}, "company_name", true},
		{"name set", &models.Business{UILanguage: "hi", Name: "Sharma Hardware"}, "industry", true},
		{"industry set", &models.Business{UILanguage: "hi", Name: "Sharma Hardware", Industry: "hardware"}, "upi", true},
		{
			"upi deferred",
			&models.Business{UILanguage: "hi", Name: "Sharma Hardware", Industry: "hardware", UPIDeferred: true},
			"done", false,
		},
		{
			"complete",
			&models.Business{UILanguage: "hi", Name: "Sharma Hardware", Industry: "hardware", UPIID: "sharma@okaxis"},
			"done", false,
		},
	}

	for _, c := range cases {
		got := onboardingFor(c.business)
		if got.Step != c.want || got.Required != c.required {
			t.Errorf("%s: got step=%q required=%v, want step=%q required=%v",
				c.name, got.Step, got.Required, c.want, c.required)
		}
	}
}

func TestBusinessPatchValidation(t *testing.T) {
	h := &Handlers{}

	t.Run("accepts a full onboarding patch", func(t *testing.T) {
		set, err := h.buildBusinessPatch(map[string]any{
			"ui_language": "hinglish",
			"name":        "  Sharma   Hardware ",
			"industry":    "hardware",
			"gst_enabled": true,
			"gstin":       "23abcde1234f1z5",
			"state_code":  "23",
			"upi_id":      "sharma@okaxis",
			"address":     map[string]any{"city": "Bhopal"},
		})
		if err != nil {
			t.Fatalf("unexpected error: %+v", err)
		}
		if set["name"] != "Sharma   Hardware" {
			t.Errorf("name not trimmed: %q", set["name"])
		}
		if set["name_normalized"] != "sharma hardware" {
			t.Errorf("normalisation wrong: %q", set["name_normalized"])
		}
		if set["gstin"] != "23ABCDE1234F1Z5" {
			t.Errorf("gstin not upper-cased: %q", set["gstin"])
		}
	})

	bad := []map[string]any{
		{"ui_language": "fr"},
		{"industry": "spaceships"},
		{"name": ""},
		{"gstin": "not-a-gstin"},
		{"phone": "12345"},
		{"upi_id": "not-a-vpa"},
		{"invoice_prefix": "TOOLONG"},
		{"address": map[string]any{"planet": "mars"}},
		{"unknown_field": true},
	}
	for _, in := range bad {
		if _, err := h.buildBusinessPatch(in); err == nil {
			t.Errorf("expected validation error for %v", in)
		}
	}
}

func TestEmailAndPhonePatterns(t *testing.T) {
	validEmails := []string{"a@b.co", "rakesh.sharma@gmail.com"}
	for _, e := range validEmails {
		if !emailRe.MatchString(e) {
			t.Errorf("expected %q to be valid", e)
		}
	}
	invalidEmails := []string{"", "a@b", "a b@c.com", "@c.com"}
	for _, e := range invalidEmails {
		if emailRe.MatchString(e) {
			t.Errorf("expected %q to be invalid", e)
		}
	}

	if !phoneRe.MatchString("9876543210") {
		t.Error("valid phone rejected")
	}
	for _, p := range []string{"1234567890", "98765", "0987654321"} {
		if phoneRe.MatchString(p) {
			t.Errorf("expected %q to be invalid", p)
		}
	}
}
