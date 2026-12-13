package httpapi

import (
	"vocalflow/api/internal/match"
)

// This file is the consistency layer: it guarantees that one spoken word maps
// to one business record no matter the accent, the script, or the spelling
// the recogniser happened to emit on that turn ("Gehu" / "Gheeun" / "गेहूँ" are one
// item; "Sham" / "Shyam" / "श्याम" resolve against the same customer list).
//
// Resolution order everywhere: exact → alias/prefix → phonetic. Anything still
// ambiguous becomes a clarifying question, never a guess.

func devToLatin(s string) string { return match.DevToLatin(s) }

func phoneticKey(s string) string { return match.PhoneticKey(s) }

func phoneticClose(a, b string) bool { return match.PhoneticClose(a, b) }
