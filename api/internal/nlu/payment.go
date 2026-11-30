package nlu

import "strings"

type PaymentDraft struct {
	CustomerName string `json:"customer_name"`
	AmountPaise  int64  `json:"amount_paise"`
	Mode         string `json:"mode"`
	FullBalance  bool   `json:"full_balance"`
}

type LedgerQuery struct {
	CustomerName string `json:"customer_name"`
}

var paymentCues = map[string]bool{
	"jama": true, "jamaa": true, "payment": true, "paid": true, "pay": true,
	"diye": true, "diya": true, "diyas": true, "mila": true, "mile": true,
	"received": true, "receive": true,
	"जमा": true, "दिया": true, "दिए": true, "मिला": true, "भुगतान": true,
}

var paymentNoise = map[string]bool{
	"payment": true, "paid": true, "pay": true, "jama": true, "jamaa": true,
	"diye": true, "diya": true, "de": true, "di": true, "mila": true, "mile": true,
	"received": true, "receive": true, "ne": true, "se": true, "from": true, "to": true,
	"ko": true, "via": true, "rupaye": true, "rupaya": true, "rupees": true, "rupee": true, "rs": true,
	"cash": true, "nakit": true, "upi": true, "gpay": true, "googlepay": true,
	"phonepe": true, "paytm": true, "bank": true, "neft": true, "imps": true,
	"cheque": true, "check": true, "card": true, "transfer": true,
	"poora": true, "pura": true, "full": true, "sab": true, "paisa": true, "paise": true,
	"kar": true, "karo": true, "kijiye": true, "kiya": true, "kiye": true, "hui": true,
	"है": true, "का": true, "के": true, "को": true, "ने": true, "से": true,
	"रुपये": true, "पैसा": true, "पूरा": true, "जमा": true, "दिया": true, "मिला": true,
}

var ledgerCues = []string{
	"baaki", "bakaya", "baki", "balance", "owed", "owes", "outstanding", "dena",
	"बाकी", "बकाया", "बैलेंस",
}

var ledgerNoise = map[string]bool{
	"baaki": true, "bakaya": true, "baki": true, "balance": true, "kitna": true,
	"hai": true, "hain": true, "ka": true, "ki": true, "ke": true, "of": true,
	"owed": true, "owes": true, "outstanding": true, "total": true, "dena": true,
	"batao": true, "batado": true, "bata": true, "bolo": true, "dikhao": true, "dijiye": true,
	"बाकी": true, "बकाया": true, "कितना": true, "है": true, "का": true, "कुल": true,
}

func looksLikeLedgerQuery(words []string) bool {
	joined := strings.Join(words, " ")
	for _, c := range ledgerCues {
		if strings.Contains(joined, c) {
			return true
		}
	}
	return false
}

func parseLedgerQuery(words []string) *LedgerQuery {
	var parts []string
	for _, w := range words {
		if ledgerNoise[w] || fillerWords[w] {
			continue
		}
		if _, ok := numWords[w]; ok {
			continue
		}
		parts = append(parts, w)
	}
	return &LedgerQuery{CustomerName: titleCase(strings.Join(parts, " "))}
}

func looksLikePayment(words []string) bool {
	for _, w := range words {
		if paymentCues[w] {
			return true
		}
	}
	joined := strings.Join(words, " ")
	return strings.Contains(joined, "paise de") || strings.Contains(joined, "paisa de") ||
		strings.Contains(joined, "payment") || strings.Contains(joined, "paisa aaya") ||
		strings.Contains(joined, "paise aaye") || strings.Contains(joined, "rupaye aaye")
}

func parsePayment(words []string) *PaymentDraft {
	d := &PaymentDraft{Mode: "cash"}

	for _, w := range words {
		switch w {
		case "upi", "gpay", "googlepay", "phonepe", "paytm":
			d.Mode = "upi"
		case "bank", "neft", "imps", "transfer":
			d.Mode = "bank"
		case "cheque", "check":
			d.Mode = "cheque"
		case "card":
			d.Mode = "card"
		case "cash", "nakit":
			d.Mode = "cash"
		}
	}

	joined := strings.Join(words, " ")
	d.FullBalance = strings.Contains(joined, "poora") || strings.Contains(joined, "pura") ||
		strings.Contains(joined, "full") || strings.Contains(joined, "पूरा")

	if amount, _, _ := findAmount(words); amount > 0 {
		d.AmountPaise = amount
	}

	var parts []string
	for _, w := range words {
		if paymentNoise[w] || fillerWords[w] || currencyWords[w] {
			continue
		}
		if _, ok := numWords[w]; ok {
			continue
		}
		if _, ok := multiplierWords[w]; ok {
			continue
		}
		if _, ok := fractionWords[w]; ok {
			continue
		}
		if _, ok := literalNumber(w); ok {
			continue
		}
		parts = append(parts, w)
	}
	d.CustomerName = titleCase(strings.Join(parts, " "))

	return d
}

// FindPriceAmount exposes findAmount for price-answer parsing: it pulls a
// bare amount ("20 rupees", "bees rupaye") out of a turn.
func FindPriceAmount(words []string) int64 {
	v, _, _ := findAmount(words)
	return v
}

// findAmount prefers a number tied to a currency or payment word, and ignores
// numbers followed by a unit (those belong to stock).
func findAmount(words []string) (int64, int, int) {
	for i := 0; i < len(words); i++ {
		v, n, ok := parseNumberAt(words, i)
		if !ok || v <= 0 {
			continue
		}
		j := i + n
		if j >= len(words) {
			continue
		}
		if _, isUnit := units[words[j]]; isUnit {
			continue
		}
		if currencyWords[words[j]] || paymentCues[words[j]] {
			return rupeesToPaise(v), i, n
		}
	}
	for i := 0; i < len(words); i++ {
		v, n, ok := parseNumberAt(words, i)
		if !ok || v <= 0 {
			continue
		}
		j := i + n
		if j < len(words) {
			if _, isUnit := units[words[j]]; isUnit {
				continue
			}
		}
		return rupeesToPaise(v), i, n
	}
	return 0, -1, 0
}
