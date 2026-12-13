package httpapi

import (
	"testing"

	"vocalflow/api/internal/stt"
)

func TestGatewayLanguage(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"en", stt.LanguageEnglish},
		{"HI", stt.LanguageHindi},
		{"hinglish", stt.LanguageHinglish},
		{"", stt.LanguageHinglish},
		{"fr", stt.LanguageHinglish},
	}
	for _, c := range cases {
		if got := gatewayLanguage(c.in); got != c.want {
			t.Errorf("gatewayLanguage(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
