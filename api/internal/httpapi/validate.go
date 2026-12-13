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

func normalize(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}
