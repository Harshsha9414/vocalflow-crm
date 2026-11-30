package nlu

import "strings"

type QueryKind string

const (
	QueryStock    QueryKind = "stock"
	QuerySales    QueryKind = "sales"
	QueryLowStock QueryKind = "low_stock"
)

type Query struct {
	Kind     QueryKind `json:"kind"`
	ItemName string    `json:"item_name,omitempty"`
	Period   string    `json:"period,omitempty"`
}

var salesWords = []string{"sale", "sales", "bikri", "bikari", "बिक्री", "सेल"}

var lowStockWords = []string{
	"low stock", "khatam", "khatm", "out of stock", "kam ho", "kam hai", "kam pad",
	"खत्म", "कम हो", "कम है", "ख़त्म",
}

var stockQueryWords = []string{"stock", "bacha", "bachha", "बचा", "स्टॉक", "remaining", "left"}

var stockQueryNoise = map[string]bool{
	"stock": true, "bacha": true, "bachha": true, "bachi": true,
	"kitna": true, "kitni": true, "hai": true, "hain": true, "batao": true, "bata": true,
	"ka": true, "ki": true, "ke": true, "of": true, "left": true, "remaining": true,
	"how": true, "much": true, "many": true, "is": true, "the": true,
	"स्टॉक": true, "बचा": true, "कितना": true, "कितनी": true, "है": true, "बताओ": true,
	"का": true, "की": true, "के": true,
}

var periodWords = map[string]string{
	"aaj": "today", "today": "today", "आज": "today",
	"kal": "yesterday", "yesterday": "yesterday", "कल": "yesterday",
	"hafte": "week", "haftey": "week", "week": "week", "सप्ताह": "week", "हफ्ते": "week",
	"mahine": "month", "mahina": "month", "month": "month", "महीने": "month", "महीना": "month",
	"saal": "year", "year": "year", "साल": "year", "varsh": "year",
}

func parseQuery(words []string) (*Query, bool) {
	// An explicit stock command is not a question, even though it contains the
	// word "stock".
	for _, w := range words {
		switch w {
		case "add", "jodo", "jod", "daalo", "dal", "aaya", "aayi", "opening", "shuruaati",
			"kharab", "expire", "waste", "adjust",
			"create", "make", "enter", "record",
			"जोड़ो", "जोड़", "डालो", "आया", "शुरुआती", "खराब",
			"बनाओ", "खरीद":
			return nil, false
		}
	}

	joined := strings.Join(words, " ")

	// Low stock is checked first: "kya khatam ho raha hai" also contains no item.
	for _, c := range lowStockWords {
		if strings.Contains(joined, c) {
			if strings.Contains(joined, "stock") || strings.Contains(joined, "maal") ||
				strings.Contains(joined, "saman") || strings.Contains(joined, "kya") ||
				strings.Contains(joined, "स्टॉक") || strings.Contains(joined, "क्या") {
				return &Query{Kind: QueryLowStock}, true
			}
		}
	}

	for _, w := range salesWords {
		if containsWord(words, w) {
			return &Query{Kind: QuerySales, Period: parsePeriod(words)}, true
		}
	}

	for _, w := range stockQueryWords {
		if containsWord(words, w) {
			return &Query{Kind: QueryStock, ItemName: extractItem(words)}, true
		}
	}

	return nil, false
}

func containsWord(words []string, needle string) bool {
	for _, w := range words {
		if w == needle {
			return true
		}
	}
	return false
}

func parsePeriod(words []string) string {
	for _, w := range words {
		if p, ok := periodWords[w]; ok {
			return p
		}
	}
	return "today"
}

func extractItem(words []string) string {
	var parts []string
	for _, w := range words {
		if stockQueryNoise[w] || fillerWords[w] {
			continue
		}
		if _, ok := units[w]; ok {
			continue
		}
		if _, ok := literalNumber(w); ok {
			continue
		}
		parts = append(parts, w)
	}
	return titleCase(strings.Join(parts, " "))
}
