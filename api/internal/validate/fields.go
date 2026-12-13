// Package validate holds the field rules shared by the voice tools and the
// committer. They mirror the HTTP business-patch rules; keeping them here stops
// the two voice paths from disagreeing about what a phone or GSTIN is.
package validate

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	phoneRe = regexp.MustCompile(`^[6-9][0-9]{9}$`)
	gstinRe = regexp.MustCompile(`^[0-9]{2}[A-Z]{5}[0-9]{4}[A-Z][1-9A-Z]Z[0-9A-Z]$`)
	stateRe = regexp.MustCompile(`^[0-9]{2}$`)
)

// NormalizeName lowercases and collapses whitespace for the search key. The
// display name keeps its own casing.
func NormalizeName(raw string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(raw)), " "))
}

// Name returns the display name after trimming and collapsing whitespace. It
// accepts 1–120 runes and rejects control characters.
func Name(raw string) (string, error) {
	s := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if s == "" {
		return "", fmt.Errorf("name is required")
	}
	if utf8.RuneCountInString(s) > 120 {
		return "", fmt.Errorf("name is too long")
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("name contains control characters")
		}
	}
	return s, nil
}

// Phone accepts an Indian mobile number and returns its ten digits. An empty
// value is allowed so an update can clear the field.
func Phone(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if !phoneRe.MatchString(s) {
		return "", fmt.Errorf("phone must be a 10-digit Indian mobile number")
	}
	return s, nil
}

// GSTIN upper-cases and validates. An empty value is allowed.
func GSTIN(raw string) (string, error) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	if s == "" {
		return "", nil
	}
	if !gstinRe.MatchString(s) {
		return "", fmt.Errorf("GSTIN doesn't look right")
	}
	return s, nil
}

// StateCode accepts a two-digit GST state code. An empty value is allowed.
func StateCode(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if !stateRe.MatchString(s) {
		return "", fmt.Errorf("state code must be two digits")
	}
	return s, nil
}
