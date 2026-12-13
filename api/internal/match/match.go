// Package match is the name-consistency layer shared by the legacy turn machine
// and the conversational tool layer.
//
// The rule it encodes is narrow and deliberate: a spoken name is resolved by
// exact match, then prefix, then phonetic skeleton. It never decides between
// several plausible names — it returns candidates, and something else (the model
// or the Decisions gate) picks.
package match

import "strings"

// Devanagari to Latin, for matching only. Stored names keep their own script.
var devLatin = map[rune]string{
	'अ': "a", 'आ': "aa", 'इ': "i", 'ई': "ii", 'उ': "u", 'ऊ': "oo",
	'ए': "e", 'ऐ': "ai", 'ओ': "o", 'औ': "au",
	'क': "k", 'ख': "kh", 'ग': "g", 'घ': "gh", 'ङ': "n",
	'च': "c", 'छ': "ch", 'ज': "j", 'झ': "jh", 'ञ': "n",
	'ट': "t", 'ठ': "th", 'ड': "d", 'ढ': "dh", 'ण': "n",
	'त': "t", 'थ': "th", 'द': "d", 'ध': "dh", 'न': "n",
	'प': "p", 'फ': "ph", 'ब': "b", 'भ': "bh", 'म': "m",
	'य': "y", 'र': "r", 'ल': "l", 'व': "v",
	'श': "sh", 'ष': "sh", 'स': "s", 'ह': "h",
	'ा': "aa", 'ि': "i", 'ी': "ii", 'ु': "u", 'ू': "oo",
	'े': "e", 'ै': "ai", 'ो': "o", 'ौ': "au",
	'ं': "n", 'ँ': "n", 'ः': "h", '्': "",
	'०': "0", '१': "1", '२': "2", '३': "3", '४': "4",
	'५': "5", '६': "6", '७': "7", '८': "8", '९': "9",
}

func DevToLatin(s string) string {
	var b strings.Builder
	for _, r := range s {
		if latin, ok := devLatin[r]; ok {
			b.WriteString(latin)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// PhoneticKey folds spelling variation so accents converge: digraphs collapse
// (sh→s, gh→g, ee→i), vowels drop, only consonants and digits survive.
// "shyam"→sym, "sham"→sm, "gehu"→gh, "gheeun"→gn.
func PhoneticKey(s string) string {
	s = DevToLatin(strings.ToLower(strings.Join(strings.Fields(s), " ")))
	for _, rep := range [][2]string{
		{"sh", "s"}, {"ch", "c"}, {"th", "t"}, {"ph", "f"},
		{"bh", "b"}, {"dh", "d"}, {"gh", "g"}, {"kh", "k"},
		{"ee", "i"}, {"oo", "u"}, {"aa", "a"}, {"ai", "e"},
	} {
		s = strings.ReplaceAll(s, rep[0], rep[1])
	}
	var b strings.Builder
	for _, r := range s {
		if r >= 'a' && r <= 'z' {
			if strings.ContainsRune("aeiou", r) {
				continue
			}
			b.WriteRune(r)
			continue
		}
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// PhoneticClose reports whether two names sound alike: identical skeletons, or
// one consonant apart. Single-consonant names are excluded — "Om" must never
// fuzzy-match "Ram".
func PhoneticClose(a, b string) bool {
	ka, kb := PhoneticKey(a), PhoneticKey(b)
	if ka == "" || kb == "" {
		return false
	}
	if ka == kb {
		return true
	}
	ra, rb := []rune(ka), []rune(kb)
	if len(ra) < 2 || len(rb) < 2 {
		return false
	}
	// One consonant apart is close only when the name still starts the same way.
	// Without this, "tel" (oil) and "dal" (lentils) collapse into one item.
	if ra[0] != rb[0] {
		return false
	}
	return Levenshtein(ka, kb) <= 1
}

func Levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	if len(ra) == 0 {
		return len(rb)
	}
	if len(rb) == 0 {
		return len(ra)
	}

	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}

	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min3(cur[j-1]+1, prev[j]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}

func min3(a, b, c int) int {
	m := a
	if b < m {
		m = b
	}
	if c < m {
		m = c
	}
	return m
}

// Candidate is one name that matched a spoken query, with the strength of the
// match. Tier 1 is exact, 2 is prefix, 3 is phonetic.
type Candidate struct {
	Index int
	Name  string
	Tier  int
}

// Rank returns up to limit candidates for query, strongest first. It never
// returns a single "winner": the caller decides, which is what keeps Go out of
// the business of guessing.
func Rank(names []string, query string, limit int) []Candidate {
	needle := strings.ToLower(strings.TrimSpace(query))
	if needle == "" {
		return nil
	}
	if limit <= 0 {
		limit = 5
	}

	var exact, prefix, phonetic []Candidate
	for i, name := range names {
		lower := strings.ToLower(name)
		switch {
		case lower == needle:
			exact = append(exact, Candidate{Index: i, Name: name, Tier: 1})
		case strings.HasPrefix(lower, needle) || strings.HasPrefix(needle, lower):
			prefix = append(prefix, Candidate{Index: i, Name: name, Tier: 2})
		case PhoneticClose(name, query):
			phonetic = append(phonetic, Candidate{Index: i, Name: name, Tier: 3})
		}
	}

	out := make([]Candidate, 0, limit)
	for _, group := range [][]Candidate{exact, prefix, phonetic} {
		for _, c := range group {
			if len(out) >= limit {
				return out
			}
			out = append(out, c)
		}
	}
	return out
}
