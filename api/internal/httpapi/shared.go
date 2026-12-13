package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"strings"

	"vocalflow/api/internal/models"
)

// Helpers shared by the surviving HTTP handlers. They live here so the legacy
// voice machine and flow files can be deleted without taking them along.

func randomID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func matchCustomerList(customers []models.Customer, name string) (*models.Customer, []models.Customer) {
	n := normalize(name)
	if n == "" {
		return nil, nil
	}

	var exact, prefix, namePrefix []models.Customer
	for i := range customers {
		c := &customers[i]
		switch {
		case c.NameNormalized == n:
			exact = append(exact, *c)
		case strings.HasPrefix(c.NameNormalized, n):
			// The spoken name may omit the rest of a longer customer name.
			prefix = append(prefix, *c)
		case strings.HasPrefix(n, c.NameNormalized+" "):
			// The parser may have carried item words into the name, e.g.
			// "Sham 10 kg wheat". The customer name is still a known prefix.
			namePrefix = append(namePrefix, *c)
		}
	}

	if len(exact) == 1 {
		return &exact[0], nil
	}
	if len(exact) > 1 {
		return nil, exact
	}
	if len(prefix) == 1 {
		return &prefix[0], nil
	}
	if len(prefix) > 1 {
		return nil, prefix
	}
	if len(namePrefix) == 1 {
		return &namePrefix[0], nil
	}
	if len(namePrefix) > 1 {
		return nil, namePrefix
	}

	// Accent/script safety net: "Sham" (heard) vs "Shyam" (saved), or
	// "श्याम" (Devanagari) vs "Shyam" (Latin). One phonetic match resolves;
	// several become a clarifying question, never a guess.
	var sounds []models.Customer
	for i := range customers {
		if phoneticClose(n, customers[i].NameNormalized) {
			sounds = append(sounds, customers[i])
		}
	}
	if len(sounds) == 1 {
		return &sounds[0], nil
	}
	if len(sounds) > 1 {
		return nil, sounds
	}
	return nil, nil
}

// max64 and min64 lived in the deleted voice machine; the analytics handler still
// needs them.
func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

// baseKeyterms is the shop vocabulary the streaming recogniser should prefer.
// Without it, "stock" is heard as "stalk" and "Gehu" as "Gheeun".
var baseKeyterms = []string{
	"stock", "bill", "customer", "grahak", "jama", "baaki",
	"gehu", "gehun", "wheat", "chawal", "rice", "cheeni", "sugar",
	"atta", "dal", "tel", "oil", "namak", "salt", "masala",
	"sabun", "biscuit", "chai", "doodh", "milk",
	"गेहूँ", "गेहूं", "चावल", "चीनी", "आटा", "दाल", "तेल",
	"नमक", "मसाला", "साबुन", "चाय", "दूध",
}
