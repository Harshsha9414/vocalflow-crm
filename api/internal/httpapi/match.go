package httpapi

import "strings"

// This file is the consistency layer: it guarantees that one spoken word maps
// to one business record no matter the accent, the script, or the spelling
// Deepgram happened to emit on that turn ("Gehu" / "Gheeun" / "गेहूँ" are one
// item; "Sham" / "Shyam" / "श्याम" resolve against the same customer list).
//
// Resolution order everywhere: exact → alias/prefix → phonetic. Anything still
// ambiguous becomes a clarifying question, never a guess.

// devLatin maps Devanagari to Latin for matching only. Stored names keep their
// original script; this just lets श्याम and Shyam meet in the middle.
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

func devToLatin(s string) string {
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

// phoneticKey folds spelling variation so accents converge: digraphs collapse
// (sh→s, gh→g, ee→i), vowels drop, only consonants + digits survive.
// "shyam"→sym, "sham"→sm, "gehu"→gh, "gheeun"→gn, "श्याम"→sym.
func phoneticKey(s string) string {
	s = devToLatin(strings.ToLower(strings.Join(strings.Fields(s), " ")))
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

// phoneticClose reports whether two names sound alike: identical skeletons,
// or one consonant apart. Single-consonant names are excluded — "Om" must
// never fuzzy-match "Ram". Ambiguity is handled by the caller: one match
// resolves, several become a clarifying question.
func phoneticClose(a, b string) bool {
	ka, kb := phoneticKey(a), phoneticKey(b)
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
	return levenshtein(ka, kb) <= 1
}
