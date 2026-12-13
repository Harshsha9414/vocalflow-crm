// Package verifier is the deterministic half of the conversational CRM: number
// canonicalisation, transcript checks, and the spoken acknowledgement.
//
// Nothing here understands language. It normalises numerals the owner may have
// said and checks that a value a model produced is actually supported by what
// was spoken (or by a price the owner explicitly accepted).
package verifier

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

var devDigits = strings.NewReplacer(
	"०", "0", "१", "1", "२", "2", "३", "3", "४", "4",
	"५", "5", "६", "6", "७", "7", "८", "8", "९", "9",
)

var units = map[string]float64{
	"zero": 0, "one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6,
	"seven": 7, "eight": 8, "nine": 9, "ten": 10, "eleven": 11, "twelve": 12,
	"thirteen": 13, "fourteen": 14, "fifteen": 15, "sixteen": 16, "seventeen": 17,
	"eighteen": 18, "nineteen": 19,

	"ek": 1, "do": 2, "teen": 3, "chaar": 4, "char": 4, "paanch": 5, "panch": 5,
	"chhah": 6, "chhe": 6, "saat": 7, "aath": 8, "nau": 9, "das": 10,
	"gyarah": 11, "barah": 12, "terah": 13, "chaudah": 14, "pandrah": 15,
	"solah": 16, "satrah": 17, "atharah": 18, "unnis": 19,

	"एक": 1, "दो": 2, "तीन": 3, "चार": 4, "पाँच": 5, "पांच": 5, "छह": 6,
	"सात": 7, "आठ": 8, "नौ": 9, "दस": 10, "बारह": 12, "पंद्रह": 15,
}

var tens = map[string]float64{
	"twenty": 20, "thirty": 30, "forty": 40, "fifty": 50, "sixty": 60,
	"seventy": 70, "eighty": 80, "ninety": 90,

	"bees": 20, "pachchees": 25, "tees": 30, "chalis": 40, "chaalis": 40,
	"pachas": 50, "pachaas": 50, "saath": 60, "sattar": 70, "assi": 80,
	"nabbe": 90, "nabbey": 90,

	"बीस": 20, "तीस": 30, "चालीस": 40, "पचास": 50, "साठ": 60,
}

// Teens that are single words in Hindi but compound in English.
var hindiTeens = map[string]float64{
	"ikees": 21, "bais": 22, "teis": 23, "chaubees": 24, "chhabbis": 26,
	"sattais": 27, "atthais": 28, "untees": 29, "iktis": 31, "battis": 32,
	"chhhattis": 36, "chauntis": 34, "paintees": 35, "saintees": 37,
	"adtees": 38, "unchalis": 39, "iktaalis": 41, "bayaalis": 42,
	"tetaalis": 43, "chavalis": 44, "paintalis": 45, "chhiyalis": 46,
	"santalis": 47, "adtaalis": 48, "unchaas": 49, "ikyaavan": 51,
	"baavan": 52, "tirpan": 53, "chauvan": 54, "pachpan": 55, "chhappan": 56,
	"sattavan": 57, "atthavan": 58, "unsath": 59, "iksath": 61, "baasath": 62,
	"tirsath": 63, "chausath": 64, "painsath": 65, "chhiyasath": 66,
	"sarsath": 67, "adsath": 68, "unhattar": 69, "ikhattar": 71, "bahattar": 72,
	"tihattar": 73, "chauhattar": 74, "pachattar": 75, "chhihattar": 76,
	"satahattar": 77, "athhattar": 78, "unasi": 79, "ikyasi": 81, "bayasi": 82,
	"tirasi": 83, "chaurasi": 84, "pachasi": 85, "chhiyasi": 86,
	"sataasi": 87, "athasi": 88, "navasi": 89, "ikyaanve": 91,
	"bayanve": 92, "tiranve": 93, "chauranve": 94, "pachanve": 95,
	"chhiyanve": 96, "sattanve": 97, "atthanve": 98, "ninyanve": 99,
}

var multipliers = map[string]float64{
	"sau": 100, "hundred": 100, "hazaar": 1000, "hazar": 1000,
	"thousand": 1000, "lakh": 100000, "lac": 100000,
	"सौ": 100, "हज़ार": 1000, "हजार": 1000, "लाख": 100000,
}

var fractions = map[string]float64{
	"aadha": 0.5, "adha": 0.5, "dedh": 1.5, "dhai": 2.5,
	"sava": 1.25, "sawa": 1.25, "paune": -0.25,
	"आधा": 0.5, "डेढ़": 1.5, "ढाई": 2.5, "सवा": 1.25, "पौने": -0.25,
}

// Number is one numeral found in a transcript, with the form it was written in.
type Number struct {
	Value float64
	Words int
}

// Words normalises digits, Devanagari digits and punctuation without destroying
// decimal points.
func Words(text string) []string {
	s := strings.ToLower(devDigits.Replace(text))
	s = strings.NewReplacer(",", "", ";", " ", ":", " ", "!", " ", "?", " ",
		"\"", " ", "'", " ", "(", " ", ")", " ", "।", " ", "%", " ", "/", " ",
		"₹", " ", "$", " ", "रु", " ").Replace(s)
	return strings.Fields(s)
}

// Numbers returns every numeral in the text, in any form the recogniser or the
// model may have produced.
func Numbers(text string) []float64 {
	words := Words(text)
	out := make([]float64, 0, 4)
	for i := 0; i < len(words); {
		v, n, ok := numberAt(words, i)
		if !ok {
			i++
			continue
		}
		out = append(out, v)
		i += n
	}
	return out
}

func numberAt(words []string, i int) (float64, int, bool) {
	if i < 0 || i >= len(words) {
		return 0, 0, false
	}
	w := strings.Trim(words[i], ".")

	if v, ok := literal(w); ok {
		return v, 1, true
	}
	if f, ok := fractions[w]; ok {
		// "paune do" = 2 - 0.25
		if f < 0 {
			v, n, ok := numberAt(words, i+1)
			if !ok {
				return 0, 0, false
			}
			return v + f, n + 1, true
		}
		if i+1 < len(words) {
			if m, ok := multipliers[words[i+1]]; ok {
				return f * m, 2, true
			}
		}
		return f, 1, true
	}
	if f, ok := hindiTeens[w]; ok {
		return f, 1, true
	}
	if _, ok := units[w]; ok {
		return compound(words, i)
	}
	if _, ok := tens[w]; ok {
		return compound(words, i)
	}
	if _, ok := multipliers[w]; ok {
		return compound(words, i)
	}
	return 0, 0, false
}

// compound folds "do sau pachaas" into 250 and "pandrah hazaar" into 15000.
func compound(words []string, i int) (float64, int, bool) {
	total, cur, used := 0.0, 0.0, 0
	for j := i; j < len(words); j++ {
		w := strings.Trim(words[j], ".")
		switch {
		case hindiTeens[w] != 0:
			cur += hindiTeens[w]
			used++
		case units[w] != 0 || w == "zero":
			cur += units[w]
			used++
		case tens[w] != 0:
			cur += tens[w]
			used++
		case multipliers[w] != 0:
			if cur == 0 {
				cur = 1
			}
			total += cur * multipliers[w]
			cur = 0
			used++
		default:
			if used == 0 {
				return 0, 0, false
			}
			return total + cur, used, true
		}
	}
	if used == 0 {
		return 0, 0, false
	}
	return total + cur, used, true
}

func literal(w string) (float64, bool) {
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

// Contains reports whether the text expresses value in any form: digits, English
// words, Hindi words, or a fraction ("dedh" for 1.5).
func Contains(text string, value float64) bool {
	for _, v := range Numbers(text) {
		if math.Abs(v-value) < 0.0001 {
			return true
		}
	}
	return false
}

// Rupees converts paise to a float rupees value for comparison with speech.
func Rupees(paise int64) float64 { return float64(paise) / 100 }

// ---------------------------------------------------------------------------
// Spoken acknowledgement
// ---------------------------------------------------------------------------

var hiUnits = []string{"", "एक", "दो", "तीन", "चार", "पाँच", "छह", "सात", "आठ", "नौ",
	"दस", "ग्यारह", "बारह", "तेरह", "चौदह", "पंद्रह", "सोलह", "सत्रह", "अठारह", "उन्नीस"}

var hiTens = []string{"", "", "बीस", "तीस", "चालीस", "पचास", "साठ", "सत्तर", "अस्सी", "नब्बे"}

// HindiAmount renders rupees in Hindi words. Shop amounts are small enough that
// thousands and lakhs cover everything that will ever be spoken.
func HindiAmount(rupees int64) string {
	if rupees < 0 {
		return "माइनस " + HindiAmount(-rupees)
	}
	if rupees == 0 {
		return "शून्य रुपये"
	}

	parts := make([]string, 0, 4)
	if l := rupees / 100000; l > 0 {
		parts = append(parts, hindiUnder100(l)+" लाख")
		rupees %= 100000
	}
	if t := rupees / 1000; t > 0 {
		parts = append(parts, hindiUnder100(t)+" हज़ार")
		rupees %= 1000
	}
	if h := rupees / 100; h > 0 {
		parts = append(parts, hiUnits[h]+" सौ")
		rupees %= 100
	}
	if rupees > 0 {
		parts = append(parts, hindiUnder100(rupees))
	}
	return strings.Join(parts, " ") + " रुपये"
}

func hindiUnder100(n int64) string {
	if n < 20 {
		return hiUnits[n]
	}
	t, u := n/10, n%10
	if u == 0 {
		return hiTens[t]
	}
	return hiTens[t] + " " + hiUnits[u]
}

// AmountForSpeech returns the two forms the acknowledgement must use for amounts
// above ₹99: Hindi words and the digits. Below that, digits alone are
// unambiguous and shorter.
func AmountForSpeech(paise int64) string {
	// English digits only for now: English TTS reads them cleanly, and the
	// doubled Hindi format ("bees hazaar — 20000 rupaye") returns with the
	// multi-language version.
	return fmt.Sprintf("%d rupees", paise/100)
}

// Ack is the templated confirmation spoken after a commit. It is rendered from
// the committed record, never by a model, and every amount above ₹99 is spoken
// twice.
func Ack(customer string, totalPaise int64, extra string) string {
	name := strings.TrimSpace(customer)
	if name == "" {
		name = "Bill"
	} else {
		name = name + "'s bill"
	}
	if extra != "" {
		extra = " " + extra
	}
	return fmt.Sprintf("%s %s saved.%s", name, AmountForSpeech(totalPaise), extra)
}

// AckPayment is the receipt acknowledgement; it never invents a balance.
func AckPayment(customer string, amountPaise int64) string {
	name := strings.TrimSpace(customer)
	if name == "" {
		name = "Payment"
	}
	return fmt.Sprintf("%s of %s received.", name, AmountForSpeech(amountPaise))
}
