package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"vocalflow/api/internal/config"
)

// LLM is the Groq (OpenAI-compatible) client. It is used for two things only:
// cleaning an ASR transcript before deterministic parsing, and structured
// extraction when the deterministic parser cannot understand a command.
//
// It never invents money. Amounts returned by the model are discarded unless
// the same number is present in the transcript, so a hallucinated total can
// never reach a bill.
type LLM struct {
	apiKey        string
	baseURL       string
	extractModel  string
	refineModel   string
	refineEnabled bool
	cloudEnabled  bool
	client        *http.Client
}

func NewLLM(c config.Config) *LLM {
	return &LLM{
		apiKey:        c.LLMAPIKey,
		baseURL:       strings.TrimRight(c.LLMBaseURL, "/"),
		extractModel:  c.LLMModel,
		refineModel:   c.LLMRefineModel,
		refineEnabled: c.LLMRefine,
		cloudEnabled:  c.LLMProvider == "auto" || c.LLMProvider == "cloud",
		client:        &http.Client{Timeout: 6 * time.Second},
	}
}

func (l *LLM) Available() bool {
	return l != nil && l.cloudEnabled && strings.TrimSpace(l.apiKey) != ""
}

func (l *LLM) Info() ProviderInfo {
	if !l.Available() {
		return ProviderInfo{Name: LLMDeterministic, Available: true}
	}
	return ProviderInfo{Name: LLMCloud, Available: true, Model: l.extractModel}
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model          string          `json:"model"`
	Messages       []chatMessage   `json:"messages"`
	Temperature    float64         `json:"temperature"`
	MaxTokens      int             `json:"max_tokens"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
}

type responseFormat struct {
	Type string `json:"type"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// Refine fixes ASR spelling and normalises Hinglish without changing facts.
// The context brief carries the open page and the focused customer/item names:
// spellings that appear there must be preserved exactly, never transliterated
// into a new word (गेहूँ must not become "Gheeun").
func (l *LLM) Refine(ctx context.Context, transcript, language, context string) (string, error) {
	if !l.Available() || !l.refineEnabled {
		return transcript, nil
	}

	user := fmt.Sprintf("Language hint: %s\nShop context: %s\nTranscript: %s", languageName(language), context, transcript)
	content, err := l.chat(ctx, l.refineModel, []chatMessage{
		{Role: "system", Content: refinePrompt},
		{Role: "user", Content: user},
	}, 0, 220, nil)
	if err != nil {
		return transcript, err
	}
	content = strings.TrimSpace(content)
	content = strings.Trim(content, "\"`")
	if content == "" || len(content) > len(transcript)*4+80 {
		return transcript, nil
	}
	if !numbersSafe(transcript, content) {
		return transcript, nil
	}
	return content, nil
}

func (l *LLM) chat(ctx context.Context, model string, messages []chatMessage, temperature float64, maxTokens int, format *responseFormat) (string, error) {
	body, err := json.Marshal(chatRequest{
		Model:          model,
		Messages:       messages,
		Temperature:    temperature,
		MaxTokens:      maxTokens,
		ResponseFormat: format,
	})
	if err != nil {
		return "", err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, l.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Authorization", "Bearer "+l.apiKey)
	httpReq.Header.Set("Content-Type", "application/json")

	res, err := l.client.Do(httpReq)
	if err != nil {
		return "", fmt.Errorf("ai: request: %w", err)
	}
	defer res.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return "", fmt.Errorf("ai: status %d: %s", res.StatusCode, truncate(string(raw), 240))
	}

	var out chatResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("ai: decode: %w", err)
	}
	if out.Error != nil {
		return "", fmt.Errorf("ai: %s", out.Error.Message)
	}
	if len(out.Choices) == 0 {
		return "", fmt.Errorf("ai: empty response")
	}
	return strings.TrimSpace(out.Choices[0].Message.Content), nil
}

const refinePrompt = `You clean speech-recognition transcripts for an Indian small-business CRM.
Rules:
- Return only the corrected transcript, no quotes, no explanation.
- Fix obvious ASR errors and spell Indian names and shop items naturally.
- Expand Hinglish/Hindi words into clear English, but keep personal names, shop names and item names in their original form.
- Preserve every number, unit, amount and negation exactly. Never add, remove or invent a fact.
- Normalise spoken amounts to digits only when the amount is unambiguous (e.g. "forty rupees" -> "40 rupees").
- If the transcript is already clean, return it unchanged.`

const extractPrompt = `You are a strict information extractor for an Indian shop CRM.
Return ONE JSON object and nothing else. Schema:
{
  "intent": "customer.create|stock.add|stock.adjust|invoice.start|invoice.finalize|payment.record|ledger.query|stock.query|sales.query|low_stock.query|unknown",
  "customer": {"name": "", "phone": "", "address": ""},
  "invoice": {"customer_name": "", "walkin": false},
  "stock": {"item": "", "qty": 0, "unit": "", "amount_mode": "rate|total|none", "rate_rupees": 0, "total_rupees": 0, "opening": false},
  "payment": {"customer_name": "", "amount_rupees": 0, "mode": "cash|upi|bank|cheque|card", "full_balance": false},
  "ledger": {"customer_name": ""},
  "query": {"kind": "stock|sales|low_stock", "item_name": "", "period": "today|yesterday|week|month|year"},
  "confidence": 0.0,
  "missing": []
}
Rules:
- Extract only what the speaker actually said. Never invent a name, phone, item, quantity, unit or amount.
- Amounts are Indian rupees. "40 rupees kilo" means rate_rupees=40, amount_mode=rate. "400 rupees total" means total_rupees=400, amount_mode=total.
- "add customer Sham" -> intent customer.create, customer.name "Sham".
- "Ramesh ko 500 jama" -> payment.record, customer_name "Ramesh", amount_rupees 500.
- "Ramesh ka kitna baaki hai" -> ledger.query, customer_name "Ramesh".
- "aaj ki sale" -> sales.query, period today.
- "gehu kitna bacha" -> stock.query, item_name "gehu".
- "stock khatam ho raha hai" -> low_stock.query.
- "bill banao Ramesh ka" -> invoice.start, customer_name "Ramesh".
- "bill pakka karo" -> invoice.finalize.
- If a required field is missing, leave it empty/0 and list it in missing.
- Never put a number in a money field unless the speaker said a number for that purpose.
- confidence is 0..1.`

func languageName(language string) string {
	switch language {
	case "hi":
		return "Hindi"
	case "hinglish":
		return "Hinglish (Hindi + English code-switching)"
	default:
		return "English (Indian accent)"
	}
}

var fenced = regexp.MustCompile("(?s)```(?:json)?\\s*(.*?)```")
var digitRun = regexp.MustCompile(`\d+`)

var spokenDigits = map[string]bool{
	"zero": true, "one": true, "two": true, "three": true, "four": true,
	"five": true, "six": true, "seven": true, "eight": true, "nine": true,
	"ek": true, "do": true, "teen": true, "chaar": true, "char": true,
	"paanch": true, "panch": true, "chhah": true, "chhe": true, "saat": true,
	"aath": true, "nau": true, "shunya": true,
}

// numbersSafe refuses a cleaned transcript when the model has altered a digit
// sequence. A phone number or amount must survive cleanup exactly; otherwise the
// raw transcript is safer.
func numbersSafe(raw, refined string) bool {
	rawRuns := digitRun.FindAllString(raw, -1)
	refRuns := digitRun.FindAllString(refined, -1)
	if len(rawRuns) > 0 {
		if strings.Join(rawRuns, "") != strings.Join(refRuns, "") {
			return false
		}
	}
	// Long spoken digit strings ("nine eight seven six...") are phone numbers.
	count := 0
	for _, w := range strings.Fields(strings.ToLower(raw)) {
		if spokenDigits[w] {
			count++
		}
	}
	if count >= 4 && len(strings.Join(refRuns, "")) != count {
		return false
	}
	return true
}

func jsonObject(s string) string {
	s = strings.TrimSpace(s)
	if m := fenced.FindStringSubmatch(s); len(m) == 2 {
		s = strings.TrimSpace(m[1])
	}
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start >= 0 && end > start {
		return s[start : end+1]
	}
	return s
}

func numberInText(value float64, text string) bool {
	if value <= 0 {
		return false
	}
	normalized := strings.ToLower(text)
	// Digits, with or without Indian grouping/decimals.
	formatted := strconv.FormatFloat(value, 'f', -1, 64)
	if strings.Contains(normalized, formatted) {
		return true
	}
	// Common spoken forms. The deterministic parser is authoritative for money;
	// this check only prevents the model from inventing a figure.
	words := map[float64][]string{
		1: {"one", "ek"}, 2: {"two", "do"}, 3: {"three", "teen"}, 4: {"four", "chaar"},
		5: {"five", "paanch"}, 6: {"six", "chhah"}, 7: {"seven", "saat"}, 8: {"eight", "aath"},
		9: {"nine", "nau"}, 10: {"ten", "das"}, 20: {"twenty", "bees"}, 25: {"twenty five", "pachchees"},
		30: {"thirty", "tees"}, 40: {"forty", "chalis"}, 50: {"fifty", "pachas"}, 60: {"sixty", "saath"},
		70: {"seventy", "sattar"}, 80: {"eighty", "assi"}, 90: {"ninety", "nabbe"},
		100: {"hundred", "sau"}, 500: {"five hundred", "paanch sau"}, 1000: {"thousand", "hazaar"},
	}
	for _, w := range words[value] {
		if strings.Contains(normalized, w) {
			return true
		}
	}
	return false
}

func digitsOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func rupeesToPaise(v float64) int64 {
	if v <= 0 {
		return 0
	}
	return int64(v*100 + 0.5)
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
