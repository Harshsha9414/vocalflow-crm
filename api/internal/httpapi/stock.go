package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"vocalflow/api/internal/match"

	"vocalflow/api/internal/models"
	"vocalflow/api/internal/repo"
)

func normalizeMode(m string) string {
	if m == "" {
		return "none"
	}
	return m
}

func (h *Handlers) listItems(w http.ResponseWriter, r *http.Request) {
	uid, ok := userIDFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "Sign in to continue.", nil)
		return
	}
	user, err := h.repo.UserByID(r.Context(), uid)
	if err != nil || user.BusinessID == nil {
		writeError(w, http.StatusConflict, "ONBOARDING_REQUIRED", "Finish onboarding first.", nil)
		return
	}

	items, err := h.repo.ListItems(r.Context(), *user.BusinessID, 500)
	if err != nil {
		h.log.Error("list items", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not load stock.", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// --- matching ------------------------------------------------------------

// stapleAliases maps common transliterations to the catalogue spelling so a
// transliterated turn ("Gheeun") still finds the "Gehu" item. It only covers
// everyday staples; anything else goes through exact/prefix/fuzzy matching.
var stapleAliases = map[string]string{
	"gehun": "gehu", "gheeun": "gehu", "ghehun": "gehu", "गेहूँ": "gehu", "गेहूं": "gehu",
	"chaval": "chawal", "चावल": "chawal",
	"chini": "cheeni", "चीनी": "cheeni",
	"aata": "atta", "आटा": "atta",
	"daal": "dal", "दाल": "dal",
	"tail": "tel", "तेल": "tel",
	"nimak": "namak", "नमक": "namak",
	"masaalas": "masala", "मसाला": "masala",
	"saabun": "sabun", "साबुन": "sabun",
	"chaay": "chai", "चाय": "chai",
	"dood": "doodh", "दूध": "doodh",
}

func canonicalStaple(n string) string {
	if c, ok := stapleAliases[n]; ok {
		return c
	}
	return n
}

func matchItem(items []models.Item, name string) (*models.Item, []models.Item) {
	n := canonicalStaple(normalize(name))
	if n == "" {
		return nil, nil
	}

	for i := range items {
		if items[i].NameNormalized == n || aliasMatch(items[i].Aliases, n) {
			return &items[i], nil
		}
	}

	type scored struct {
		item models.Item
		dist int
	}
	var candidates []scored
	for i := range items {
		d := levenshtein(n, items[i].NameNormalized)
		if d <= 2 || strings.HasPrefix(items[i].NameNormalized, n) || strings.HasPrefix(n, items[i].NameNormalized) ||
			phoneticClose(n, items[i].NameNormalized) {
			candidates = append(candidates, scored{items[i], d})
		}
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	sort.Slice(candidates, func(a, b int) bool { return candidates[a].dist < candidates[b].dist })

	out := make([]models.Item, 0, len(candidates))
	for _, c := range candidates {
		out = append(out, c.item)
	}
	if len(out) == 1 {
		return &out[0], nil
	}
	if out[0].NameNormalized == out[1].NameNormalized {
		return &out[0], nil
	}
	return nil, out
}

func aliasMatch(aliases []string, n string) bool {
	for _, a := range aliases {
		if normalize(a) == n {
			return true
		}
	}
	return false
}

func levenshtein(a, b string) int { return match.Levenshtein(a, b) }

func min3(a, b, c int) int {
	if a < b && a < c {
		return a
	}
	if b < c {
		return b
	}
	return c
}

// --- formatting ----------------------------------------------------------

func formatINR(paise int64) string {
	neg := paise < 0
	if neg {
		paise = -paise
	}
	rupees := paise / 100
	frac := paise % 100

	s := strconv.FormatInt(rupees, 10)
	if len(s) > 3 {
		head, tail := s[:len(s)-3], s[len(s)-3:]
		var groups []string
		for len(head) > 2 {
			groups = append([]string{head[len(head)-2:]}, groups...)
			head = head[:len(head)-2]
		}
		if head != "" {
			groups = append([]string{head}, groups...)
		}
		s = strings.Join(groups, ",") + "," + tail
	}
	out := fmt.Sprintf("₹%s.%02d", s, frac)
	if neg {
		return "-" + out
	}
	return out
}

func formatQty(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func titleCaseName(s string) string {
	parts := strings.Fields(s)
	for i, p := range parts {
		r := []rune(p)
		if len(r) == 0 {
			continue
		}
		if r[0] >= 'a' && r[0] <= 'z' {
			r[0] -= 32
		}
		parts[i] = string(r)
	}
	return strings.Join(parts, " ")
}

var _ = repo.ErrNotFound

var errInvoiceCustomer = errors.New("invoice customer is invalid")
