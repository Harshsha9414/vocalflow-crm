package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// The scorer is harness-only. It measures what the recogniser heard, so it
// accepts any spelling variant of a name or a number. It is deliberately more
// forgiving than the product: product money handling still comes from the
// verifier, not from this file.

type Check struct {
	Kind string `json:"kind"` // name | number | tag
	Want string `json:"want"`
	OK   bool   `json:"ok"`
}

type Score struct {
	Checks       []Check `json:"checks"`
	NamesHit     int     `json:"names_hit"`
	NamesTotal   int     `json:"names_total"`
	NumbersHit   int     `json:"numbers_hit"`
	NumbersTotal int     `json:"numbers_total"`
}

func (s Score) AllHit() bool {
	return s.NamesHit == s.NamesTotal && s.NumbersHit == s.NumbersTotal
}

var devDigits = strings.NewReplacer(
	"०", "0", "१", "1", "२", "2", "३", "3", "४", "4",
	"५", "5", "६", "6", "७", "7", "८", "8", "९", "9",
)

var punctuation = strings.NewReplacer(
	",", " ", ";", " ", ":", " ", "!", " ", "?", " ",
	"\"", " ", "'", " ", "(", " ", ")", " ", "-", " ",
	"।", " ", "॥", " ", "%", " ", "/", " ",
)

// normalizeWords folds case and Devanagari digits and strips punctuation, but
// keeps the text intact enough for substring matching.
func normalizeWords(s string) string {
	s = strings.ToLower(s)
	s = devDigits.Replace(s)
	s = punctuation.Replace(s)
	return " " + strings.Join(strings.Fields(s), " ") + " "
}

// variants are accepted spellings for the vocabulary in eval/dictation.json.
// A recogniser that hears the word but spells it differently is correct.
var variants = map[string][]string{
	"biscuits":  {"biscuit", "biscuits", "bisikit", "बिस्किट"},
	"chawal":    {"chawal", "chaval", "chaawal", "rice", "चावल"},
	"tel":       {"tel", "tail", "oil", "तेल"},
	"cheeni":    {"cheeni", "chini", "sugar", "चीनी"},
	"atta":      {"atta", "aata", "flour", "आटा"},
	"dal":       {"dal", "daal", "दाल"},
	"sabun":     {"sabun", "saboon", "soap", "साबुन"},
	"gehu":      {"gehu", "gehun", "wheat", "गेहूँ", "गेहूं", "गेहू"},
	"shyam":     {"shyam", "sham", "shyaam", "श्याम", "शाम"},
	"ramesh":    {"ramesh", "ramesh", "रमेश"},
	"sunita":    {"sunita", "सुनीता"},
	"anita":     {"anita", "अनीता"},
	"imran":     {"imran", "इमरान"},
	"devi":      {"devi", "देवी"},
	"walkin":    {"cash", "walk in", "walkin", "कैश"},
	"full":      {"poora", "pura", "pure", "full", "sab", "पूरा", "पूरे", "सब"},
	"cash":      {"cash", "nagad", "नगद", "कैश"},
	"upi":       {"upi", "यूपीआई"},
	"cheque":    {"cheque", "check", "चेक"},
	"today":     {"aaj", "today", "आज"},
	"yesterday": {"kal", "yesterday", "कल"},
	"week":      {"week", "hafte", "हफ्ते"},
	"month":     {"mahine", "mahina", "month", "महीने"},
	"dozen":     {"dozen", "darjan", "दर्जन"},
}

// hasVariant reports whether the transcript contains the expected word in any
// accepted script or spelling. A multi-word name ("Anita Devi") needs every
// part, because the recogniser may split or join it differently.
func hasVariant(transcript, want string) bool {
	norm := strings.TrimSpace(normalizeWords(transcript))
	key := strings.ToLower(strings.TrimSpace(want))

	if v, ok := variants[key]; ok {
		for _, a := range v {
			if strings.Contains(norm, strings.TrimSpace(normalizeWords(a))) {
				return true
			}
		}
		return false
	}
	if strings.Contains(key, " ") {
		for _, part := range strings.Fields(key) {
			if !hasVariant(transcript, part) {
				return false
			}
		}
		return true
	}
	return strings.Contains(norm, strings.TrimSpace(normalizeWords(key)))
}

// ---- numbers ---------------------------------------------------------------

var numWords = map[string]float64{
	"zero": 0, "one": 1, "two": 2, "three": 3, "four": 4, "five": 5,
	"six": 6, "seven": 7, "eight": 8, "nine": 9, "ten": 10,
	"eleven": 11, "twelve": 12, "thirteen": 13, "fourteen": 14, "fifteen": 15,
	"sixteen": 16, "seventeen": 17, "eighteen": 18, "nineteen": 19,
	"twenty": 20, "thirty": 30, "forty": 40, "fifty": 50, "sixty": 60,
	"seventy": 70, "eighty": 80, "ninety": 90,

	"ek": 1, "do": 2, "teen": 3, "chaar": 4, "char": 4, "paanch": 5, "panch": 5,
	"chhah": 6, "chhe": 6, "saat": 7, "aath": 8, "nau": 9, "das": 10,
	"gyarah": 11, "barah": 12, "terah": 13, "chaudah": 14, "pandrah": 15,
	"solah": 16, "satrah": 17, "atharah": 18, "unnis": 19, "bees": 20,
	"ikees": 21, "bais": 22, "teis": 23, "chaubees": 24, "pachchees": 25,
	"chhabbis": 26, "sattais": 27, "atthais": 28, "untees": 29,
	"tees": 30, "chalis": 40, "chaalis": 40, "pachas": 50, "pachaas": 50,
	"saath": 60, "sattar": 70, "assi": 80, "nabbe": 90, "nabbey": 90,

	"एक": 1, "दो": 2, "तीन": 3, "चार": 4, "पाँच": 5, "पांच": 5, "छह": 6,
	"सात": 7, "आठ": 8, "नौ": 9, "दस": 10, "बीस": 20, "पचास": 50, "सौ": 100,
}

var multWords = map[string]float64{
	"sau": 100, "hundred": 100, "hazaar": 1000, "hazar": 1000, "thousand": 1000,
	"lakh": 100000, "lac": 100000, "सौ": 100, "हज़ार": 1000, "हजार": 1000, "लाख": 100000,
}

var fracWords = map[string]float64{
	"aadha": 0.5, "adha": 0.5, "dedh": 1.5, "dhai": 2.5, "sava": 1.25, "sawa": 1.25,
	"आधा": 0.5, "डेढ़": 1.5, "ढाई": 2.5, "सवा": 1.25,
}

// extractNumbers pulls every number it can find from a transcript, in any of the
// forms a recogniser may emit: digits, English words, Hindi words, fractions and
// compound multipliers ("do hazaar", "sawa sau", "paune do").
func extractNumbers(text string) []float64 {
	clean := strings.ToLower(devDigits.Replace(text))
	clean = strings.NewReplacer(",", "", ";", " ", ":", " ", "!", " ", "?", " ", "\"", " ",
		"'", " ", "(", " ", ")", " ", "।", " ", "॥", " ", "%", " ", "/", " ").Replace(clean)
	words := strings.Fields(clean)

	var out []float64
	for i := 0; i < len(words); i++ {
		v, n, ok := parseNumberAt(words, i)
		if !ok {
			continue
		}
		out = append(out, v)
		i += n - 1
	}
	return out
}

func parseNumberAt(words []string, i int) (float64, int, bool) {
	if i < 0 || i >= len(words) {
		return 0, 0, false
	}
	w := strings.Trim(words[i], ".")

	if v, ok := literalNumber(w); ok {
		return v, 1, true
	}
	if v, ok := fracWords[w]; ok {
		if i+1 < len(words) {
			if m, ok := multWords[words[i+1]]; ok {
				return v * m, 2, true
			}
		}
		return v, 1, true
	}
	if w == "paune" || w == "पौने" {
		v, n, ok := parseNumberAt(words, i+1)
		if !ok {
			return 0, 0, false
		}
		return v - 0.25, n + 1, true
	}
	if _, ok := numWords[w]; ok {
		return parseCompound(words, i)
	}
	if _, ok := multWords[w]; ok {
		return parseCompound(words, i)
	}
	return 0, 0, false
}

// parseCompound folds "do sau pachaas" into 250 and "pandrah hazaar" into 15000.
func parseCompound(words []string, i int) (float64, int, bool) {
	total, cur, consumed := 0.0, 0.0, 0
	for j := i; j < len(words); j++ {
		w := strings.Trim(words[j], ".")
		if v, ok := numWords[w]; ok {
			if m, isMult := multWords[w]; isMult && v >= 100 {
				if cur == 0 {
					cur = 1
				}
				total += cur * m
				cur = 0
			} else {
				cur += v
			}
			consumed++
			continue
		}
		if v, ok := multWords[w]; ok {
			if cur == 0 {
				cur = 1
			}
			total += cur * v
			cur = 0
			consumed++
			continue
		}
		if v, ok := fracWords[w]; ok && consumed == 0 {
			cur += v
			consumed++
			continue
		}
		break
	}
	if consumed == 0 {
		return 0, 0, false
	}
	return total + cur, consumed, true
}

func literalNumber(w string) (float64, bool) {
	if w == "" {
		return 0, false
	}
	for _, r := range w {
		if (r < '0' || r > '9') && r != '.' {
			return 0, false
		}
	}
	v, err := strconv.ParseFloat(w, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// hasNumber reports whether the transcript contains the wanted value, either as
// a parsed number or as the digits themselves.
func hasNumber(transcript string, want float64, numbers []float64) bool {
	for _, v := range numbers {
		if math.Abs(v-want) < 0.0001 {
			return true
		}
	}
	form := strconv.FormatFloat(want, 'f', -1, 64)
	return strings.Contains(normalizeWords(transcript), " "+form+" ")
}

// ---- expect walk -----------------------------------------------------------

// scoreClip turns the `expect` block of one dictation line into pass/fail
// checks. It walks the JSON generically so a new line needs no scorer change.
func scoreClip(transcript string, expect map[string]any) Score {
	sc := Score{Checks: []Check{}}
	numbers := extractNumbers(transcript)

	addName := func(kind, want string) {
		ok := hasVariant(transcript, want)
		sc.Checks = append(sc.Checks, Check{Kind: kind, Want: want, OK: ok})
		sc.NamesTotal++
		if ok {
			sc.NamesHit++
		}
	}
	addNumber := func(want float64) {
		ok := hasNumber(transcript, want, numbers)
		sc.Checks = append(sc.Checks, Check{Kind: "number", Want: fmt.Sprintf("%g", want), OK: ok})
		sc.NumbersTotal++
		if ok {
			sc.NumbersHit++
		}
	}

	var walk func(m map[string]any)
	walk = func(m map[string]any) {
		for k, raw := range m {
			switch k {
			case "tool", "decision", "walkin", "full_balance":
				if b, ok := raw.(bool); ok && b {
					alias := k
					if k == "full_balance" {
						alias = "full"
					}
					addName("tag", alias)
				}
			case "customer", "item", "mode", "period":
				if s, ok := raw.(string); ok && s != "" {
					addName("name", s)
				}
			case "items":
				if list, ok := raw.([]any); ok {
					for _, entry := range list {
						if em, ok := entry.(map[string]any); ok {
							walk(em)
						}
					}
				}
			default:
				v, ok := raw.(float64)
				if !ok {
					continue
				}
				switch {
				case strings.HasSuffix(k, "_paise"):
					addNumber(v / 100)
				case k == "gst_rate_bp":
					addNumber(v / 100)
				case k == "qty" || k == "limit":
					addNumber(v)
				}
			}
		}
	}
	walk(expect)
	return sc
}
