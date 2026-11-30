package nlu

import (
	"regexp"
	"strconv"
	"strings"
)

type StockDraft struct {
	ItemName    string  `json:"item"`
	ItemID      string  `json:"item_id,omitempty"`
	GSTRateBP   int     `json:"gst_rate_bp,omitempty"`
	Qty         float64 `json:"qty"`
	SpokenUnit  string  `json:"spoken_unit"`
	Unit        string  `json:"unit"`
	UnitKind    string  `json:"unit_kind"`
	QtyBase     float64 `json:"qty_base"`
	AmountMode  string  `json:"amount_mode,omitempty"` // "", "rate", "total"
	AmountPaise int64   `json:"amount_paise,omitempty"`
	RatePaise   int64   `json:"rate_paise,omitempty"`
	TotalPaise  int64   `json:"total_paise,omitempty"`
	Opening     bool    `json:"opening,omitempty"`
	Reason      string  `json:"reason,omitempty"`
}

type unitDef struct {
	canonical string
	kind      string
	factor    float64
}

// Known units. Anything else (thaili, packet) is stored verbatim as a custom
// unit rather than converted — an awkward record beats a wrong one.
var units = map[string]unitDef{
	"kg": {"kg", "weight", 1}, "kilo": {"kg", "weight", 1}, "kilos": {"kg", "weight", 1},
	"kilogram": {"kg", "weight", 1}, "kilograms": {"kg", "weight", 1}, "kgs": {"kg", "weight", 1},
	"g": {"kg", "weight", 0.001}, "gram": {"kg", "weight", 0.001}, "grams": {"kg", "weight", 0.001}, "gm": {"kg", "weight", 0.001},
	"quintal": {"kg", "weight", 100}, "quintals": {"kg", "weight", 100},
	"tonne": {"kg", "weight", 1000}, "ton": {"kg", "weight", 1000}, "tons": {"kg", "weight", 1000},
	"किलो": {"kg", "weight", 1}, "किलोग्राम": {"kg", "weight", 1},
	"ग्राम":   {"kg", "weight", 0.001},
	"क्विंटल": {"kg", "weight", 100}, "टन": {"kg", "weight", 1000},

	"litre": {"litre", "volume", 1}, "liter": {"litre", "volume", 1}, "litres": {"litre", "volume", 1},
	"liters": {"litre", "volume", 1}, "ltr": {"litre", "volume", 1},
	"ml":   {"litre", "volume", 0.001},
	"लीटर": {"litre", "volume", 1}, "लिटर": {"litre", "volume", 1},

	"piece": {"piece", "count", 1}, "pieces": {"piece", "count", 1}, "pcs": {"piece", "count", 1}, "nag": {"piece", "count", 1},
	"पीस":   {"piece", "count", 1},
	"dozen": {"piece", "count", 12}, "dozens": {"piece", "count", 12}, "darjan": {"piece", "count", 12},

	"metre": {"metre", "length", 1}, "meter": {"metre", "length", 1}, "metres": {"metre", "length", 1}, "meters": {"metre", "length", 1},
	"मीटर": {"metre", "length", 1},

	"bori": {"bori", "custom", 1}, "boris": {"bori", "custom", 1}, "bora": {"bori", "custom", 1},
	"बोरी": {"bori", "custom", 1},
	"bag":  {"bag", "custom", 1}, "bags": {"bag", "custom", 1},
	"peti": {"peti", "custom", 1}, "petis": {"peti", "custom", 1},
	"box": {"box", "custom", 1}, "boxes": {"box", "custom", 1},
	"thaili": {"thaili", "custom", 1}, "packet": {"packet", "custom", 1}, "packets": {"packet", "custom", 1},
	"थैली": {"thaili", "custom", 1}, "पैकेट": {"packet", "custom", 1},
}

var numWords = map[string]float64{
	"one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "seven": 7, "eight": 8, "nine": 9, "ten": 10,
	"eleven": 11, "twelve": 12, "thirteen": 13, "fourteen": 14, "fifteen": 15, "sixteen": 16, "seventeen": 17,
	"eighteen": 18, "nineteen": 19, "twenty": 20, "thirty": 30, "forty": 40, "fifty": 50, "sixty": 60,
	"seventy": 70, "eighty": 80, "ninety": 90,

	"ek": 1, "do": 2, "teen": 3, "chaar": 4, "char": 4, "paanch": 5, "panch": 5, "chhah": 6, "chhe": 6,
	"saat": 7, "aath": 8, "nau": 9, "das": 10, "gyarah": 11, "barah": 12, "terah": 13, "chaudah": 14,
	"pandrah": 15, "solah": 16, "satrah": 17, "atharah": 18, "unnis": 19, "bees": 20, "pachchees": 25,
	"tees": 30, "pachas": 50, "pachaas": 50, "saath": 60, "sattar": 70, "assi": 80, "nabbe": 90, "nabbey": 90,
	"एक": 1, "दो": 2, "तीन": 3, "चार": 4, "पाँच": 5, "पांच": 5, "छह": 6, "सात": 7, "आठ": 8, "नौ": 9, "दस": 10,
	"बीस": 20, "पचास": 50, "सौ": 100,
}

var multiplierWords = map[string]float64{
	"sau": 100, "hundred": 100, "hazaar": 1000, "hazar": 1000, "thousand": 1000,
	"lakh": 100000, "lac": 100000, "सौ": 100, "हज़ार": 1000, "हजार": 1000, "लाख": 100000,
}

var fractionWords = map[string]float64{
	"aadha": 0.5, "adha": 0.5, "dedh": 1.5, "dhai": 2.5, "sava": 1.25, "sawa": 1.25, "आधा": 0.5,
}

var currencyWords = map[string]bool{
	"rupaye": true, "rupaya": true, "rupees": true, "rupee": true, "rs": true, "₹": true,
	"रुपये": true, "रुपया": true, "रुपए": true,
}

// nameNoise are pronouns and discourse fillers that STT leaves inside a
// sentence but that can never be an item name: "गेहूं ... वह भी" is wheat,
// not "Wheat Vah Bhi".
var nameNoise = map[string]bool{
	"vah": true, "veh": true, "वह": true, "वे": true, "यह": true, "ये": true, "वो": true,
	"bhi": true, "bhee": true, "भी": true,
	"hai": true, "hain": true, "tha": true, "the": true, "ho": true,
	"है": true, "हैं": true, "था": true, "थे": true, "हो": true,
	"that": true, "this": true, "these": true, "those": true, "it": true, "its": true,
	"also": true, "too": true, "then": true, "so": true,
}

// gluedNumUnit matches STT-glued quantity tokens: "100kg", "10kilo".
var gluedNumUnit = regexp.MustCompile(`^(\d+(?:\.\d+)?)([a-zA-Z\x{0900}-\x{097F}]+)$`)

// SplitGluedNumberUnits splits STT-glued tokens like "100kg" into number +
// unit so the quantity rules see them. The suffix must be a known unit or
// currency word; anything else ("2nd") is left untouched. Idempotent.
func SplitGluedNumberUnits(words []string) []string {
	out := make([]string, 0, len(words))
	for _, w := range words {
		m := gluedNumUnit.FindStringSubmatch(w)
		if m == nil {
			out = append(out, w)
			continue
		}
		if suf := strings.ToLower(m[2]); isUnitWord(suf) || currencyWords[suf] {
			out = append(out, m[1], suf)
			continue
		}
		out = append(out, w)
	}
	return out
}

var totalCues = []string{"total", "kul", "poore", "pure", "pura", "sab", "पूरा", "कुल", "सब"}

var rateCues = []string{"per", "prati", "rate", "each", "cost", "price", "pricing", "hisaab", "hisab", "प्रति", "हिसाब"}

var stockCommandWords = map[string]bool{
	"stock": true, "stocks": true, "stalk": true, "stalks": true, "stok": true,
	"add": true, "jodo": true, "jod": true, "jodna": true, "daalo": true, "dal": true,
	"remove": true, "removed": true,
	"aaya": true, "aayaa": true, "aayi": true, "maal": true, "mein": true, "me": true, "of": true,
	"ka": true, "ki": true, "ke": true, "karo": true, "kar": true, "do": true, "karो": true,
	"create": true, "make": true, "enter": true, "record": true,
	"item": true, "product": true, "purchase": true,
	"स्टॉक": true, "जोड़ो": true, "जोड़": true, "डालो": true, "आया": true, "माल": true, "में": true,
	"बनाओ": true, "बनाओगे": true, "आइटम": true, "प्रोडक्ट": true, "खरीद": true, "करो": true,
}

var adjustWords = []string{"kharab", "kharab", "expire", "expired", "waste", "nikal", "kam", "adjust", "खराब", "कम", "निकल"}

var openingWords = []string{"opening", "shuruaati", "shuru", "शुरुआती", "शुरू"}

var fillerWords = map[string]bool{
	"the": true, "a": true, "an": true, "some": true, "and": true, "aur": true, "please": true,
	"kripya": true, "ji": true, "ka": true, "ki": true, "ke": true, "of": true, "par": true,
	"at": true, "for": true, "with": true, "from": true, "as": true,
	"to": true, "too": true, "into": true,
	"ko": true, "ne": true, "se": true, "mein": true, "me": true,
	"का": true, "की": true, "के": true, "को": true, "ने": true, "से": true,
	"में": true, "मैं": true, "पर": true, "तक": true,
	"अरे": true, "hey": true, "hello": true,
}

// ParseStock extracts a quantity, unit, item and price from an utterance.
// It returns false when there is no quantity+unit pair, which is what keeps
// "add customer Rakesh 987..." from being mistaken for stock.
func ParseStock(words []string) (*StockDraft, bool) {
	words = SplitGluedNumberUnits(words)
	qty := 0.0
	qtyStart, qtyLen, unitIdx := -1, 0, -1
	var def unitDef
	var spokenUnit string

	for i := 0; i < len(words); i++ {
		v, n, ok := parseNumberAt(words, i)
		if !ok || v <= 0 {
			continue
		}
		j := i + n
		if j >= len(words) {
			continue
		}
		d, ok := units[words[j]]
		if !ok {
			continue
		}
		qty, qtyStart, qtyLen, unitIdx, def, spokenUnit = v, i, n, j, d, words[j]
		break
	}
	if unitIdx == -1 {
		return nil, false
	}

	amount, amountIdx, amountLen := 0.0, -1, 0
	for i := 0; i < len(words); i++ {
		if i >= qtyStart && i < qtyStart+qtyLen {
			continue
		}
		if i == unitIdx {
			continue
		}
		v, n, ok := parseNumberAt(words, i)
		if !ok || v <= 0 {
			continue
		}
		j := i + n
		if j < len(words) && currencyWords[words[j]] {
			amount, amountIdx, amountLen = v, i, n
			break
		}
	}

	mode := ""
	if amountIdx >= 0 {
		tail := strings.Join(words[amountIdx+amountLen:], " ")
		head := strings.Join(words[:amountIdx], " ")
		switch {
		case containsAny(tail, totalCues) || containsAny(head, totalCues):
			// "total 40 rupaye" and "40 rupaye total" both mean the amount is
			// authoritative.
			mode = "total"
		case containsAny(tail, rateCues) || containsAny(head, rateCues):
			mode = "rate"
		default:
			// "500 kilo gehu 40 rupaye kilo" — a unit after the amount is a
			// per-unit cue.
			for _, w := range words[amountIdx+amountLen:] {
				if _, ok := units[w]; ok {
					mode = "rate"
					break
				}
			}
		}
	}

	var parts []string
	skip := func(i int) bool {
		if i >= qtyStart && i < qtyStart+qtyLen {
			return true
		}
		if i == unitIdx {
			return true
		}
		if amountIdx >= 0 && i >= amountIdx && i < amountIdx+amountLen {
			return true
		}
		w := words[i]
		if stockCommandWords[w] || currencyWords[w] || fillerWords[w] || stockCueWord(w) {
			return true
		}
		if commandWords[w] || invoiceWords[w] {
			return true
		}
		if nameNoise[w] {
			return true
		}
		if _, ok := units[w]; ok {
			return true
		}
		if _, ok := numWords[w]; ok {
			return true
		}
		if _, ok := multiplierWords[w]; ok {
			return true
		}
		if _, ok := literalNumber(w); ok {
			return true
		}
		switch w {
		case "gst", "percent", "%", "जीएसटी", "प्रतिशत":
			return true
		}
		if _, ok := fractionWords[w]; ok {
			return true
		}
		if w == "paune" {
			return true
		}
		for _, a := range adjustWords {
			if w == a {
				return true
			}
		}
		for _, o := range openingWords {
			if w == o {
				return true
			}
		}
		switch w {
		case "ho", "gaya", "gayi", "hua", "hui", "गया", "हुआ", "हुई":
			return true
		}
		return false
	}

	for i := range words {
		if skip(i) {
			continue
		}
		parts = append(parts, words[i])
	}

	draft := &StockDraft{
		ItemName:   titleCase(strings.Join(parts, " ")),
		Qty:        qty,
		SpokenUnit: spokenUnit,
		Unit:       def.canonical,
		UnitKind:   def.kind,
		QtyBase:    qty * def.factor,
		AmountMode: mode,
		GSTRateBP:  parseGSTRate(words),
		Opening:    containsAny(strings.Join(words, " "), openingWords),
	}
	if amount > 0 {
		draft.AmountPaise = rupeesToPaise(amount)
		switch mode {
		case "rate":
			draft.RatePaise = rupeesToPaise(amount)
		case "total":
			draft.TotalPaise = rupeesToPaise(amount)
		}
	}
	// A nameless quantity ("bees kilo") still parses: the caller fills the
	// item from context (bill head, pending question) or asks for it. A
	// missing name must never become a wrong name.
	return draft, true
}

func stockCueWord(w string) bool {
	for _, c := range totalCues {
		if w == c {
			return true
		}
	}
	for _, c := range rateCues {
		if w == c {
			return true
		}
	}
	return false
}

func containsAny(s string, needles []string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}

func rupeesToPaise(v float64) int64 {
	return int64(v*100 + 0.5)
}

// parseNumberAt parses a numeric expression starting at i and returns how many
// tokens it consumed. It supports digits, English and Hindi number words, the
// Hindi fractions (dedh/dhai/sava/aadha) and "paune X" = X - 1/4.
func parseNumberAt(words []string, i int) (float64, int, bool) {
	if i < 0 || i >= len(words) {
		return 0, 0, false
	}
	w := words[i]

	if v, ok := literalNumber(w); ok {
		return v, 1, true
	}
	if v, ok := fractionWords[w]; ok {
		if i+1 < len(words) {
			if m, ok := multiplierWords[words[i+1]]; ok {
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
	// A bare multiplier is a quantity on its own: "hundred kilograms",
	// "sau kilo". parseCompound treats a leading multiplier as ×1.
	if _, ok := multiplierWords[w]; ok {
		return parseCompound(words, i)
	}
	return 0, 0, false
}

func parseCompound(words []string, i int) (float64, int, bool) {
	total, cur := 0.0, 0.0
	consumed := 0

	for j := i; j < len(words); j++ {
		w := words[j]
		if v, ok := numWords[w]; ok {
			if _, isMult := multiplierWords[w]; isMult && v >= 100 {
				if cur == 0 {
					cur = 1
				}
				total += cur * v
				cur = 0
			} else {
				cur += v
			}
			consumed++
			continue
		}
		if v, ok := multiplierWords[w]; ok {
			if cur == 0 {
				cur = 1
			}
			total += cur * v
			cur = 0
			consumed++
			continue
		}
		if v, ok := fractionWords[w]; ok && consumed == 0 {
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
	clean := strings.ReplaceAll(w, ",", "")
	if clean == "" {
		return 0, false
	}
	for _, r := range clean {
		if (r < '0' || r > '9') && r != '.' {
			return 0, false
		}
	}
	v, err := strconv.ParseFloat(clean, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func parseGSTRate(words []string) int {
	set := map[float64]int{0: 0, 5: 500, 12: 1200, 18: 1800, 28: 2800}
	for i, w := range words {
		if w == "gst" || w == "जीएसटी" {
			if i+1 < len(words) {
				if v, _, ok := parseNumberAt(words, i+1); ok {
					if bp, ok := set[v]; ok {
						return bp
					}
				}
			}
		}
		if w == "percent" || w == "प्रतिशत" || w == "%" {
			if i > 0 {
				if v, _, ok := parseNumberAt(words, i-1); ok {
					if bp, ok := set[v]; ok {
						return bp
					}
				}
			}
		}
	}
	return 0
}
