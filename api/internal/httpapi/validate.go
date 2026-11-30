package httpapi

import (
	"regexp"
	"strings"
)

var (
	emailRe  = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
	phoneRe  = regexp.MustCompile(`^[6-9][0-9]{9}$`)
	gstinRe  = regexp.MustCompile(`^[0-9]{2}[A-Z]{5}[0-9]{4}[A-Z][1-9A-Z]Z[0-9A-Z]$`)
	upiRe    = regexp.MustCompile(`^[a-zA-Z0-9.\-_]{2,}@[a-zA-Z]{2,}$`)
	prefixRe = regexp.MustCompile(`^[A-Z0-9]{2,4}$`)
	stateRe  = regexp.MustCompile(`^[0-9]{2}$`)
)

// The 12 categories offered at onboarding, plus "other". Stored as stable
// snake_case ids; the client owns the display strings in both languages.
var industries = map[string]bool{
	"kirana":            true,
	"hardware":          true,
	"sanitary":          true,
	"garments":          true,
	"electronics":       true,
	"mobile":            true,
	"medical":           true,
	"auto_parts":        true,
	"building_material": true,
	"stationery":        true,
	"cosmetics":         true,
	"food_supply":       true,
	"other":             true,
}

var uiLanguages = map[string]bool{
	"hi":       true,
	"en":       true,
	"hinglish": true,
}

func normalize(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}
