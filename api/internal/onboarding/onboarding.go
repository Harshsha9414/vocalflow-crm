// Package onboarding owns the onboarding step order, the default values used
// when an owner skips a step, and the deterministic fallbacks that keep the flow
// usable when the LLM is unavailable.
//
// The API is the source of truth: the client renders the step returned by
// Next, and the interpret/skip endpoints refuse a step that does not match the
// server state. Nothing here writes to the database.
package onboarding

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"vocalflow/api/internal/models"
)

type Step string

const (
	StepLanguage    Step = "language"
	StepCompanyName Step = "company_name"
	StepIndustry    Step = "industry"
	StepUPI         Step = "upi"
	StepDone        Step = "done"
)

// Order is the client-visible sequence. StepLanguage is shown as the gate
// before the business exists; the rest are business fields.
var Order = []Step{StepLanguage, StepCompanyName, StepIndustry, StepUPI}

// Next is the single source of truth for "what does this business still need".
func Next(b *models.Business) Step {
	if b == nil || b.UILanguage == "" {
		return StepLanguage
	}
	if b.Name == "" {
		return StepCompanyName
	}
	if b.Industry == "" {
		return StepIndustry
	}
	if b.UPIID == "" && !b.UPIDeferred {
		return StepUPI
	}
	return StepDone
}

func IsStep(s string) bool {
	switch Step(s) {
	case StepLanguage, StepCompanyName, StepIndustry, StepUPI:
		return true
	default:
		return false
	}
}

// Industries is the canonical allowlist. The client owns the display strings;
// this package owns the stable ids so the API and the LLM cannot drift.
var Industries = map[string]bool{
	"kirana":            true,
	"hardware":          true,
	"sanitary":          true,
	"garments":          true,
	"electronics":       true,
	"mobile":            true,
	"medical":           true,
	"auto_parts":        true,
	"building_material": true,
	"stationery":        true,
	"cosmetics":         true,
	"food_supply":       true,
	"other":             true,
}

var UILanguages = map[string]bool{
	"hi":       true,
	"en":       true,
	"hinglish": true,
}

func IsIndustry(s string) bool { return Industries[strings.TrimSpace(s)] }
func IsLanguage(s string) bool { return UILanguages[strings.TrimSpace(s)] }

// IndustryIDs returns a sorted copy for prompts and tests.
func IndustryIDs() []string {
	ids := make([]string, 0, len(Industries))
	for id := range Industries {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

type Source string

const (
	SourceLLM           Source = "llm"
	SourceDeterministic Source = "deterministic"
	SourceFallback      Source = "fallback"
)

// Reason codes are machine-readable; the client localizes them.
const (
	ReasonEmpty           = "empty_transcript"
	ReasonNoName          = "no_name"
	ReasonUnknownIndustry = "unknown_industry"
	ReasonInvalidUPI      = "invalid_upi"
	ReasonUnknownLanguage = "unknown_language"
	ReasonLLMUnavailable  = "llm_unavailable"
)

type Answer struct {
	Value      string  `json:"value"`
	Valid      bool    `json:"valid"`
	Confidence float64 `json:"confidence"`
	Source     Source  `json:"source"`
	Reason     string  `json:"reason,omitempty"`
}

// Extractor is implemented by *ai.LLM. Keeping it as an interface here lets the
// service be tested with a fake and stops the onboarding package from importing
// the provider client.
type Extractor interface {
	ExtractOnboarding(ctx context.Context, step, transcript, language string) (value string, confidence float64, err error)
}

type Service struct {
	LLM Extractor
}

func NewService(llm Extractor) *Service { return &Service{LLM: llm} }

// Interpret turns a transcript into a proposed answer. The LLM is used for the
// free-form steps (language, company name, industry). UPI is always parsed
// deterministically so a financial identifier never leaves the server.
//
// A failed or invalid LLM answer falls through to a deterministic parser; if
// that also fails, the answer is invalid and the card offers Retry/Edit.
func (s *Service) Interpret(ctx context.Context, step Step, transcript, language string) Answer {
	transcript = strings.TrimSpace(transcript)
	if transcript == "" {
		return Answer{Valid: false, Reason: ReasonEmpty, Source: SourceDeterministic}
	}

	if step == StepUPI {
		v := NormalizeUPI(transcript)
		if v == "" {
			return Answer{Valid: false, Reason: ReasonInvalidUPI, Source: SourceDeterministic}
		}
		return Answer{Value: v, Valid: true, Confidence: 1, Source: SourceDeterministic}
	}

	if s != nil && s.LLM != nil {
		if v, conf, err := s.LLM.ExtractOnboarding(ctx, string(step), transcript, language); err == nil {
			if clean, ok := validate(step, v); ok {
				return Answer{Value: clean, Valid: true, Confidence: clamp01(conf), Source: SourceLLM}
			}
		}
	}

	switch step {
	case StepLanguage:
		if v, ok := ParseLanguage(transcript); ok {
			return Answer{Value: v, Valid: true, Confidence: 0.9, Source: SourceFallback}
		}
		return Answer{Valid: false, Reason: ReasonUnknownLanguage, Source: SourceFallback}
	case StepIndustry:
		if v, ok := MatchIndustry(transcript); ok {
			return Answer{Value: v, Valid: true, Confidence: 0.85, Source: SourceFallback}
		}
		return Answer{Valid: false, Reason: ReasonUnknownIndustry, Source: SourceFallback}
	case StepCompanyName:
		if v, ok := CleanName(transcript); ok {
			return Answer{Value: v, Valid: true, Confidence: 0.7, Source: SourceFallback}
		}
		return Answer{Valid: false, Reason: ReasonNoName, Source: SourceFallback}
	default:
		return Answer{Valid: false, Reason: ReasonEmpty, Source: SourceFallback}
	}
}

func validate(step Step, raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	switch step {
	case StepLanguage:
		v := strings.ToLower(strings.TrimSpace(raw))
		switch v {
		case "english":
			v = "en"
		case "hindi":
			v = "hi"
		case "mixed", "mixed language":
			v = "hinglish"
		}
		return v, IsLanguage(v)
	case StepIndustry:
		v := strings.ToLower(strings.TrimSpace(raw))
		return v, IsIndustry(v)
	case StepCompanyName:
		return ValidateName(raw)
	default:
		return "", false
	}
}

// ValidateName is shared by the LLM result, the fallback, and the typed Edit
// path. It only normalises whitespace and surrounding punctuation; it never
// rewrites the owner's name.
func ValidateName(raw string) (string, bool) {
	s := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	s = strings.Trim(s, " \t\r\n\"'“”.。")
	if s == "" || utf8.RuneCountInString(s) > 120 {
		return "", false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	return s, true
}

var (
	// Ordered longest/most-specific first. Each pattern requires a name/naam
	// word or an explicit "is/hai", so a shop literally called "Shop No. 5"
	// is not stripped to "No. 5".
	namePrefixes = []*regexp.Regexp{
		regexp.MustCompile(`(?i)^\s*(?:the\s+)?(?:my\s+|mera\s+|meri\s+)?(?:company|business|shop|store|dukaan|dukan|firm)\s+(?:ka\s+|ki\s+)?(?:name|naam)\s*(?:is|hai)?\s+`),
		regexp.MustCompile(`(?i)^\s*(?:the\s+)?(?:my\s+|mera\s+|meri\s+)?(?:company|business|shop|store|dukaan|dukan|firm)\s+(?:is|hai)\s+`),
		regexp.MustCompile(`(?i)^\s*(?:the\s+)?name\s+is\s+`),
		regexp.MustCompile(`(?i)^\s*(?:my\s+|mera\s+|meri\s+)?naam\s+(?:is|hai)?\s+`),
		regexp.MustCompile(`^\s*(?:मेरी|मेरा|हमारी|हमारा)\s*(?:दुकान|कंपनी|व्यवसाय|फर्म)\s*(?:का|की)?\s*(?:नाम)?\s*(?:है)?\s+`),
		regexp.MustCompile(`^\s*(?:मेरा|मेरी)\s*नाम\s*(?:है)?\s+`),
	}
	nameTrailingFiller = regexp.MustCompile(`(?i)\s+(?:hai|है)\s*$`)
)

// CleanName is the deterministic fallback used when the LLM is unavailable. It
// strips common spoken prefixes and trailing fillers, then validates. It does
// not transliterate; the card always offers Edit so the owner can correct it.
func CleanName(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	for _, re := range namePrefixes {
		if loc := re.FindStringIndex(s); loc != nil && loc[0] == 0 {
			s = s[loc[1]:]
			break
		}
	}
	s = nameTrailingFiller.ReplaceAllString(s, "")
	return ValidateName(s)
}

// ParseLanguage recognises English, Hindi and Hinglish in either script. The
// product accepts the common Devanagari spellings with and without the nukta.
func ParseLanguage(text string) (string, bool) {
	t := strings.ToLower(text)
	hinglish := strings.Contains(t, "hinglish") ||
		strings.Contains(t, "mix") ||
		strings.Contains(t, "मिक्स")
	hindi := strings.Contains(t, "hindi") ||
		strings.Contains(t, "हिंदी") ||
		strings.Contains(t, "हिन्दी") ||
		strings.Contains(t, "हिन्दि")
	english := strings.Contains(t, "english") ||
		strings.Contains(t, "angrezi") ||
		strings.Contains(t, "अंग्रेज़ी") ||
		strings.Contains(t, "अंग्रेजी") ||
		strings.Contains(t, "इंग्लिश")
	if hinglish || (hindi && english) {
		return "hinglish", true
	}
	if hindi {
		return "hi", true
	}
	if english {
		return "en", true
	}
	return "", false
}

type industryKeywords struct {
	id    string
	words []string
}

// Mirrors web/lib/copy.ts, with a few extra common spellings. The LLM is the
// primary matcher; this list is the no-LLM fallback and the server-side sanity
// check.
var industryIndex = []industryKeywords{
	{"kirana", []string{"grocery", "kirana", "general store", "provisions", "ration", "किराना", "दुकान"}},
	{"hardware", []string{"hardware", "tools", "paint", "cement", "हार्डवेयर", "औजार"}},
	{"sanitary", []string{"sanitary", "bathroom", "plumbing", "pipe", "सैनिटरी", "नल"}},
	{"garments", []string{"garment", "clothes", "clothing", "cloth", "fabric", "saree", "kapde", "कपड़ा", "कपड़े"}},
	{"electronics", []string{"electronic", "tv", "appliance", "electric", "इलेक्ट्रॉनिक्स"}},
	{"mobile", []string{"mobile", "phone", "sim", "accessory", "मोबाइल", "फोन"}},
	{"medical", []string{"medical", "pharmacy", "medicine", "chemist", "dawai", "dawa", "मेडिकल", "दवा"}},
	{"auto_parts", []string{"auto", "car", "bike", "spare", "parts", "गाड़ी", "ऑटो"}},
	{"building_material", []string{"building", "material", "brick", "sand", "steel", "बिल्डिंग", "ईंट"}},
	{"stationery", []string{"stationery", "book", "pen", "copy", "स्टेशनरी", "किताब"}},
	{"cosmetics", []string{"cosmetic", "beauty", "makeup", "cream", "कॉसमेटिक", "सौंदर्य"}},
	{"food_supply", []string{"food", "snack", "restaurant", "catering", "खाना", "खाने"}},
	{"other", []string{"other", "something else", "different", "कुछ और"}},
}

func MatchIndustry(text string) (string, bool) {
	t := strings.ToLower(text)
	bestID := ""
	bestLen := 0
	for _, in := range industryIndex {
		for _, w := range in.words {
			if strings.Contains(t, strings.ToLower(w)) {
				if n := utf8.RuneCountInString(w); n > bestLen {
					bestID = in.id
					bestLen = n
				}
			}
		}
	}
	return bestID, bestID != ""
}

var (
	upiPrefixRe = regexp.MustCompile(`(?i)^(?:my\s+)?upi(?:\s+id)?(?:\s+is)?\s+`)
	upiHiPrefix = regexp.MustCompile(`(?i)^(?:mera|meri)\s+upi(?:\s+id)?\s+`)
	upiThisIsRe = regexp.MustCompile(`(?i)^(?:it|this)\s+is\s+`)
	upiAtRe     = regexp.MustCompile(`(?i)\s+(?:at\s+the\s+rate(?:\s+of)?|at\s+rate|at|add|et|एट)\s+`)
	upiDotRe    = regexp.MustCompile(`(?i)\s+(?:dot|point|डॉट)\s+`)
	upiUnderRe  = regexp.MustCompile(`(?i)\s+(?:underscore|under\s+score|अंडरस्कोर)\s+`)
	upiDashRe   = regexp.MustCompile(`(?i)\s+(?:dash|hyphen|डैश)\s+`)
	upiTailRe   = regexp.MustCompile(`(?i)\s+(?:please|thanks|thankyou|thankyouverymuch|haan|hai|is)\s*$`)
	upiUnsafe   = regexp.MustCompile(`[^a-z0-9._-]`)
	upiEdge     = regexp.MustCompile(`^[._-]+|[._-]+$`)
	upiValid    = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9._-]{1,255})@[a-z]{2,}$`)
)

// NormalizeUPI turns "sharma at okaxis" or "sharma dot one at okhdfcbank" into
// a VPA. It returns "" whenever it cannot produce a valid-looking VPA, so the
// card asks again instead of saving a guessed handle.
func NormalizeUPI(text string) string {
	s := strings.ToLower(strings.TrimSpace(text))
	if s == "" {
		return ""
	}
	s = upiPrefixRe.ReplaceAllString(s, "")
	s = upiHiPrefix.ReplaceAllString(s, "")
	s = upiThisIsRe.ReplaceAllString(s, "")

	s = upiAtRe.ReplaceAllString(s, "@")
	s = upiDotRe.ReplaceAllString(s, ".")
	s = upiUnderRe.ReplaceAllString(s, "_")
	s = upiDashRe.ReplaceAllString(s, "-")
	s = strings.Join(strings.Fields(s), " ")

	at := strings.Index(s, "@")
	if at < 0 {
		return ""
	}
	local := strings.ReplaceAll(s[:at], " ", "")
	domain := strings.TrimSpace(s[at+1:])
	if i := strings.Index(domain, "@"); i >= 0 {
		domain = domain[:i]
	}
	domain = upiTailRe.ReplaceAllString(domain, "")
	domain = strings.ReplaceAll(domain, " ", "")

	local = upiEdge.ReplaceAllString(upiUnsafe.ReplaceAllString(local, ""), "")
	domain = upiEdge.ReplaceAllString(upiUnsafe.ReplaceAllString(domain, ""), "")
	if local == "" || domain == "" {
		return ""
	}
	upi := local + "@" + domain
	if !upiValid.MatchString(upi) {
		return ""
	}
	return upi
}

// DefaultBusinessName is used when the owner skips the company-name step. The
// placeholder is deliberately personal and obviously editable.
func DefaultBusinessName(owner string) string {
	owner = strings.Join(strings.Fields(strings.TrimSpace(owner)), " ")
	if owner == "" {
		return "My Shop"
	}
	const suffix = "'s Shop"
	max := 120 - utf8.RuneCountInString(suffix)
	r := []rune(owner)
	if len(r) > max {
		r = r[:max]
	}
	return strings.TrimSpace(string(r)) + suffix
}

// DefaultPatch is the server-owned value used by the skip endpoint. It is fed
// through the normal business-patch validator, so a skip cannot bypass the
// same name/language/industry rules as a typed answer.
func DefaultPatch(step Step, ownerName string) map[string]any {
	switch step {
	case StepLanguage:
		return map[string]any{"ui_language": "en", "voice_language": "en"}
	case StepCompanyName:
		return map[string]any{"name": DefaultBusinessName(ownerName)}
	case StepIndustry:
		return map[string]any{"industry": "other"}
	case StepUPI:
		return map[string]any{"upi_deferred": true}
	default:
		return nil
	}
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
