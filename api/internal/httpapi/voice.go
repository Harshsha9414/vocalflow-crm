package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/bson/primitive"

	"vocalflow/api/internal/models"
	"vocalflow/api/internal/nlu"
	"vocalflow/api/internal/repo"
	"vocalflow/api/internal/stt"
)

const (
	maxTurnAudio = 2 << 20 // 60s of 16kHz PCM16 is ~1.9MB
	turnTTL      = 10 * time.Minute
)

type clientMsg struct {
	Type       string         `json:"type"`
	TurnID     string         `json:"turn_id,omitempty"`
	SessionID  string         `json:"session_id,omitempty"`
	Text       string         `json:"text,omitempty"`
	ProposalID string         `json:"proposal_id,omitempty"`
	OptionID   string         `json:"option_id,omitempty"`
	Debug      bool           `json:"debug,omitempty"`
	Language   string         `json:"language,omitempty"`
	Mode       string         `json:"mode,omitempty"`
	Context    *clientContext `json:"context,omitempty"`
	T          int64          `json:"t,omitempty"`
}

type clientContext struct {
	Page       string `json:"page,omitempty"`
	CustomerID string `json:"customer_id,omitempty"`
	InvoiceID  string `json:"invoice_id,omitempty"`
	ItemID     string `json:"item_id,omitempty"`
}

// proposal is stored in Redis between the "is this right?" card and the "yes".
// It is never a database write.
type proposal struct {
	ID         string
	Intent     string
	Customer   *nlu.CustomerDraft `json:"customer,omitempty"`
	Stock      *nlu.StockDraft    `json:"stock,omitempty"`
	Invoice    *invoiceProposal   `json:"invoice,omitempty"`
	Payment    *paymentProposal   `json:"payment,omitempty"`
	ItemID     string             `json:"item_id,omitempty"`
	ItemName   string             `json:"item_name,omitempty"`
	InvoiceID  string             `json:"invoice_id,omitempty"`
	PaymentID  string             `json:"payment_id,omitempty"`
	CustomerID string             `json:"customer_id,omitempty"`
	NewItem    bool               `json:"new_item,omitempty"`
	Warnings   []string           `json:"warnings"`
	Source     string             `json:"source"`
	CreatedAt  time.Time          `json:"created_at"`
}

type voiceConn struct {
	h        *Handlers
	ws       *websocket.Conn
	user     *models.User
	business *models.Business

	sessionID   string
	turnID      string
	audio       []byte
	live        stt.LiveSession
	liveDone    atomic.Bool
	resumed     bool
	turnStarted time.Time
	sttMs       int64
	sttProvider string
	llmCalls    int
	refineMs    int64
	extractMs   int64
	audioBytes  int
	debug       bool
	language    string
	mode        string // "command" (default) or "dictation"
	context     resolvedContext
}

type resolvedContext struct {
	Page         string
	CustomerID   primitive.ObjectID
	CustomerName string
	InvoiceID    primitive.ObjectID
	ItemID       primitive.ObjectID
	ItemName     string
}

func (h *Handlers) voiceWS(w http.ResponseWriter, r *http.Request) {
	uid, ok := userIDFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "Sign in to continue.", nil)
		return
	}

	// WebSockets are not covered by CORS, so the Origin header is checked here.
	if origin := r.Header.Get("Origin"); origin != "" && !h.originAllowed(origin) {
		writeError(w, http.StatusForbidden, "ORIGIN_NOT_ALLOWED", "This origin is not allowed.", nil)
		return
	}

	user, err := h.repo.UserByID(r.Context(), uid)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "Session is no longer valid.", nil)
		return
	}
	var business *models.Business
	if user.BusinessID == nil {
		// Voice onboarding runs before the business record exists. The
		// connection is allowed for dictation only; a command turn is rejected
		// once the client declares its mode.
		business = nil
	} else {
		business, err = h.repo.BusinessByID(r.Context(), *user.BusinessID)
		if err != nil && !errors.Is(err, repo.ErrNotFound) {
			writeError(w, http.StatusConflict, "ONBOARDING_REQUIRED", "Business not found.", nil)
			return
		}
		if errors.Is(err, repo.ErrNotFound) {
			business = nil
		}
	}

	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // origin checked above
		CompressionMode:    websocket.CompressionDisabled,
	})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(maxTurnAudio + 64*1024)

	vc := &voiceConn{h: h, ws: ws, user: user, business: business}
	vc.sendReady()
	vc.loop(r.Context())
}

func (vc *voiceConn) loop(ctx context.Context) {
	for {
		typ, data, err := vc.ws.Read(ctx)
		if err != nil {
			return
		}

		switch typ {
		case websocket.MessageBinary:
			if len(vc.audio)+len(data) > maxTurnAudio {
				vc.audio = vc.audio[:0]
				vc.closeLive()
				vc.fail("TURN_TOO_LONG", "बहुत लंबा हो गया। छोटा बोलिए।", "That was too long. Try a shorter phrase.", true)
				continue
			}
			vc.audio = append(vc.audio, data...)
			vc.streamAudioChunk(data)

		case websocket.MessageText:
			var msg clientMsg
			if err := json.Unmarshal(data, &msg); err != nil {
				vc.fail("BAD_REQUEST", "अनुरोध समझ नहीं आया।", "Malformed message.", true)
				continue
			}
			vc.handle(ctx, msg)
		}
	}
}

func (vc *voiceConn) handle(ctx context.Context, msg clientMsg) {
	switch msg.Type {
	case "ping":
		_ = vc.send(map[string]any{"type": "pong", "t": msg.T})

	case "start":
		if msg.SessionID != "" {
			vc.sessionID = msg.SessionID
		}
		if vc.sessionID == "" {
			vc.sessionID = randomID()
		}
		vc.turnID = msg.TurnID
		if vc.turnID == "" {
			vc.turnID = randomID()
		}
		if msg.Debug {
			vc.debug = true
		}
		vc.context = vc.resolveContext(ctx, msg.Context)
		vc.language = stt.NormalizeLanguage(msg.Language)
		if !vc.supportsLanguage(vc.language) {
			requested := vc.language
			vc.language = stt.LanguageEnglish
			vc.fail("LANGUAGE_UNAVAILABLE",
				"इस भाषा के लिए रिमोट speech key चाहिए। अभी English में बोलिए।",
				fmt.Sprintf("%s needs a remote speech key. English is available right now.", requested),
				false)
		}
		switch msg.Mode {
		case "dictation":
			vc.mode = "dictation"
		default:
			vc.mode = "command"
		}
		if vc.business == nil && vc.mode != "dictation" {
			vc.fail("ONBOARDING_REQUIRED", "पहले सेटअप पूरा कीजिए।", "Finish voice setup first.", false)
			return
		}
		vc.audio = vc.audio[:0]
		vc.turnStarted = time.Now()
		vc.sttMs = 0
		vc.sttProvider = ""
		vc.llmCalls = 0
		vc.refineMs = 0
		vc.extractMs = 0
		vc.liveDone.Store(false)
		vc.openLiveSession(ctx)
		_ = vc.send(map[string]any{
			"type": "listening", "turn_id": vc.turnID,
			"language": vc.language, "mode": vc.mode,
		})

		// Only the first start on a connection restores a pending card. Later
		// starts mean the user is speaking again, and must not resurrect it.
		if !vc.resumed {
			vc.resumed = true
			if p, err := vc.loadProposal(ctx); err == nil {
				vc.sendProposal(p)
			}
		}

	case "utterance_end":
		vc.transcribeAndProcess(ctx)

	case "text":
		vc.turnStarted = time.Now()
		vc.sttMs = 0
		vc.sttProvider = ""
		vc.llmCalls = 0
		if msg.Context != nil {
			vc.context = vc.resolveContext(ctx, msg.Context)
		}
		if msg.Language != "" {
			vc.language = stt.NormalizeLanguage(msg.Language)
		}
		if vc.language == "" {
			vc.language = stt.LanguageEnglish
		}
		vc.mode = "command"
		if msg.Debug {
			vc.debug = true
		}
		text := strings.TrimSpace(msg.Text)
		if text == "" {
			vc.fail("EMPTY_TEXT", "कुछ लिखिए।", "Type something first.", true)
			return
		}
		_ = vc.send(map[string]any{
			"type": "transcript", "text": text, "confidence": 1.0, "language": "typed", "source": "typed",
			"raw_text": text, "refined": false,
		})
		vc.process(ctx, text, "typed")

	case "option":
		if msg.Debug {
			vc.debug = true
		}
		vc.turnStarted = time.Now()
		vc.sttMs = 0
		vc.llmCalls = 0
		vc.refineMs = 0
		vc.extractMs = 0
		vc.handleOption(ctx, msg.OptionID)

	case "confirm":
		vc.confirm(ctx, msg.ProposalID)

	case "deny":
		vc.discard(ctx)

	case "cancel":
		vc.clearDraft(ctx)
		vc.discard(ctx)

	case "finalize":
		vc.finalizeInvoice(ctx, "voice")

	default:
		vc.fail("UNKNOWN_MESSAGE", "समझ नहीं आया।", "Unknown message type.", true)
	}
}

// baseKeyterms is the shop vocabulary Deepgram should prefer. Without it,
// "stock" is heard as "stalk" and "Gehu" as "Gheeun". Single words only;
// Nova-3 keyterms take no weights.
var baseKeyterms = []string{
	"stock", "bill", "customer", "grahak", "jama", "baaki",
	"gehu", "gehun", "wheat", "chawal", "rice", "cheeni", "sugar",
	"atta", "dal", "tel", "oil", "namak", "salt", "masala",
	"sabun", "biscuit", "chai", "doodh", "milk",
	"गेहूँ", "गेहूं", "चावल", "चीनी", "आटा", "दाल", "तेल",
	"नमक", "मसाला", "साबुन", "चाय", "दूध",
}

func (vc *voiceConn) sttKeyterms(ctx context.Context) []string {
	terms := make([]string, 0, 80)
	terms = append(terms, baseKeyterms...)
	if vc.business == nil {
		return terms
	}
	if items, err := vc.h.repo.ListItems(ctx, vc.business.ID, 40); err == nil {
		for _, it := range items {
			if len(terms) >= 65 {
				break
			}
			terms = append(terms, it.Name)
		}
	}
	if customers, err := vc.h.repo.ListCustomers(ctx, vc.business.ID, 20); err == nil {
		for _, c := range customers {
			if len(terms) >= 80 {
				break
			}
			terms = append(terms, c.Name)
		}
	}
	return terms
}

// openLiveSession starts a streaming transcription turn when the active
// provider supports it. Audio then flows to the recogniser as it is spoken;
// if the stream cannot open, the turn transparently falls back to buffering
// the audio and transcribing it at the end.
func (vc *voiceConn) openLiveSession(ctx context.Context) {
	vc.closeLive()
	lt, ok := vc.h.stt.(stt.LiveTranscriber)
	if !ok {
		return
	}
	sess, err := lt.DialLive(ctx, stt.Request{
		SampleRate: 16000,
		Language:   vc.language,
		Keyterms:   vc.sttKeyterms(ctx),
	})
	if err != nil {
		vc.h.log.Warn("live stt unavailable; using buffered turn", "err", err)
		return
	}
	sess.OnInterim(func(text string) {
		if vc.liveDone.Load() {
			return
		}
		_ = vc.send(map[string]any{
			"type": "transcript", "text": text, "interim": true,
			"confidence": 0, "language": vc.language, "source": "voice",
		})
	})
	vc.live = sess
}

// streamAudioChunk forwards one captured PCM16 chunk to the live session.
// The chunk is always also kept in vc.audio so a failed stream can fall back
// to the buffered one-shot path.
func (vc *voiceConn) streamAudioChunk(data []byte) {
	if vc.live == nil {
		return
	}
	if err := vc.live.WritePCM(pcm16(data)); err != nil {
		vc.h.log.Warn("live stt write failed; falling back to buffer", "err", err)
		vc.closeLive()
	}
}

// finishLive ends the live turn and returns its finalized transcript.
func (vc *voiceConn) finishLive() (stt.Result, error) {
	live := vc.live
	vc.live = nil
	if live == nil {
		return stt.Result{}, stt.ErrUnavailable
	}
	defer live.Close()
	res, err := live.Finish()
	vc.liveDone.Store(true)
	return res, err
}

func (vc *voiceConn) closeLive() {
	if vc.live != nil {
		vc.live.Close()
		vc.live = nil
	}
}

func (vc *voiceConn) transcribeAndProcess(ctx context.Context) {
	if len(vc.audio) < 3200 { // 100ms
		vc.fail("NO_SPEECH", "आवाज़ नहीं आई। फिर बोलिए।", "I didn't hear anything. Try again.", true)
		return
	}

	pcm := pcm16(vc.audio)
	vc.audioBytes = len(vc.audio)
	vc.audio = vc.audio[:0]

	started := time.Now()
	vc.refineMs = 0
	vc.extractMs = 0
	var res stt.Result
	var err error
	if vc.live != nil {
		res, err = vc.finishLive()
		if err != nil {
			vc.h.log.Warn("live stt failed; falling back to buffered turn", "err", err, "turn", vc.turnID)
			res, err = vc.h.stt.Transcribe(ctx, stt.Request{
				PCM:        pcm,
				SampleRate: 16000,
				Language:   vc.language,
				Keyterms:   vc.sttKeyterms(ctx),
			})
		}
	} else {
		res, err = vc.h.stt.Transcribe(ctx, stt.Request{
			PCM:        pcm,
			SampleRate: 16000,
			Language:   vc.language,
			Keyterms:   vc.sttKeyterms(ctx),
		})
	}
	vc.sttMs = time.Since(started).Milliseconds()
	vc.sttProvider = res.Provider
	if err != nil {
		if errors.Is(err, stt.ErrNoSpeech) {
			vc.failEscalating(ctx, "NO_SPEECH", "आवाज़ नहीं आई। फिर बोलिए।", "I didn't hear anything. Try again.", true)
			return
		}
		if errors.Is(err, stt.ErrLanguageUnsupported) {
			vc.fail("LANGUAGE_UNAVAILABLE",
				"इस भाषा के लिए रिमोट speech key चाहिए। अभी English में बोलिए।",
				"That language needs a remote speech key. English is available right now.", false)
			return
		}
		vc.h.log.Warn("stt failed", "err", err, "turn", vc.turnID)
		vc.failEscalating(ctx, "STT_FAILED", "सुनने में दिक्कत हुई। फिर बोलिए।", "Could not transcribe that. Try again.", true)
		return
	}

	raw := strings.TrimSpace(res.Text)
	refined := raw

	rawParse := nlu.Parse(raw)
	needsRefine := vc.mode == "dictation" || rawParse.Intent == nlu.IntentUnknown || rawParse.Confidence < 0.75
	if needsRefine && vc.h.llm != nil && vc.h.llm.Available() && vc.h.cfg.LLMRefine {
		refineStart := time.Now()
		vc.llmCalls++
		if fixed, err := vc.h.llm.Refine(ctx, raw, vc.language, vc.turnContextBrief()); err == nil && strings.TrimSpace(fixed) != "" {
			refined = strings.TrimSpace(fixed)
		} else if err != nil {
			vc.h.log.Warn("llm refine failed", "err", err, "turn", vc.turnID)
		}
		vc.refineMs = time.Since(refineStart).Milliseconds()
	}

	// The cleanup model transliterates ("गेहूँ" -> "Gheeun") while the raw
	// transcript is often the more faithful record. Parse both and keep the
	// stronger one; ties go to the raw transcript.
	chosen := refined
	if vc.mode != "dictation" {
		refinedParse := nlu.Parse(refined)
		if rawParse.Intent != nlu.IntentUnknown &&
			(refinedParse.Intent == nlu.IntentUnknown || refinedParse.Confidence < rawParse.Confidence) {
			chosen = raw
		}
	}

	_ = vc.send(map[string]any{
		"type":         "transcript",
		"text":         chosen,
		"raw_text":     raw,
		"refined":      chosen != raw,
		"confidence":   res.Confidence,
		"language":     res.Language,
		"stt_provider": res.Provider,
		"source":       "voice",
		"ms":           time.Since(started).Milliseconds(),
		"stt_ms":       vc.sttMs,
		"refine_ms":    vc.refineMs,
	})

	if vc.mode == "dictation" {
		return
	}
	vc.process(ctx, chosen, "voice")
}

// turnContextBrief tells the model where the owner is: the open page, the
// focused customer/item/invoice, and the business. The deterministic parser
// already resolves names against the database; the model gets this brief so a
// low-confidence turn is interpreted in context instead of in a vacuum.
func (vc *voiceConn) turnContextBrief() string {
	var b strings.Builder
	if vc.business != nil && vc.business.Name != "" {
		b.WriteString("business: " + vc.business.Name + "; ")
	}
	if vc.context.Page != "" {
		b.WriteString("page: " + vc.context.Page + "; ")
	}
	if vc.context.CustomerName != "" {
		b.WriteString("focused customer: " + vc.context.CustomerName + "; ")
	}
	if vc.context.ItemName != "" {
		b.WriteString("focused item: " + vc.context.ItemName + "; ")
	}
	out := strings.TrimSuffix(strings.TrimSpace(b.String()), ";")
	if out == "" {
		return "no page context"
	}
	return out
}

// shouldRefineTranscript implements the cost rule: a confident deterministic
// command must not spend a paid LLM request on cosmetic cleanup. Refinement is
// reserved for dictation or turns the rules cannot understand.
func shouldRefineTranscript(raw, mode string) bool {
	if mode == "dictation" {
		return true
	}
	p := nlu.Parse(raw)
	return p.Intent == nlu.IntentUnknown || p.Confidence < 0.75
}

func (vc *voiceConn) peekClarify(ctx context.Context) (pendingClarify, bool) {
	raw, err := vc.h.rdb.Get(ctx, vc.clarifyKey()).Bytes()
	if err != nil {
		return pendingClarify{}, false
	}
	var c pendingClarify
	if err := json.Unmarshal(raw, &c); err != nil {
		return pendingClarify{}, false
	}
	return c, true
}

func (vc *voiceConn) lastClarifyKey() string {
	return vc.clarifyKey() + ":last"
}

// rememberClarify keeps the dropped question for 60s so an explicit option
// button (Skip / rate / total) still lands even if a stray turn consumed the
// live one first. It never auto-applies: only an explicit option uses it.
func (vc *voiceConn) rememberClarify(ctx context.Context, c pendingClarify) {
	b, err := json.Marshal(c)
	if err != nil {
		return
	}
	_ = vc.h.rdb.Set(ctx, vc.lastClarifyKey(), b, 60*time.Second).Err()
}

func (vc *voiceConn) takeLastClarify(ctx context.Context) (pendingClarify, bool) {
	raw, err := vc.h.rdb.GetDel(ctx, vc.lastClarifyKey()).Bytes()
	if err != nil {
		return pendingClarify{}, false
	}
	var c pendingClarify
	if err := json.Unmarshal(raw, &c); err != nil {
		return pendingClarify{}, false
	}
	return c, true
}

// answerClarify handles one turn spoken while a clarifying question is
// pending. It returns true when the turn was consumed (as the answer, or as
// a cancel-all). It returns false when the turn is a fresh command or is not
// an answer at all — the stale question is already gone (consumed on take)
// and the turn is processed normally below. Nothing unexecuted is kept.
func (vc *voiceConn) answerClarify(ctx context.Context, c pendingClarify, text, source string) bool {
	parsed := nlu.Parse(text)

	// "ruko" / "cancel" / "band" abandon everything in flight, including the
	// pending question itself.
	if parsed.Intent == nlu.IntentCancel || parsed.Intent == nlu.IntentDeny {
		// "no" / "nahi" alone still mean "no phone" for a phone question;
		// that is handled in the customer_phone branch below.
		if c.Kind != "customer_phone" || !isSkipAnswer(text) {
			vc.clearDraft(ctx)
			vc.discard(ctx)
			return true
		}
	}

	switch c.Kind {
	case "customer_phone":
		if c.Customer == nil {
			return false
		}
		if phone := nlu.ExtractPhone(text); phone != "" {
			c.Customer.Phone = phone
			vc.proposeCustomerRecord(ctx, c.Customer, nil, c.Source)
			return true
		}
		if isSkipAnswer(text) {
			c.Customer.Phone = ""
			vc.proposeCustomerRecord(ctx, c.Customer, nil, c.Source)
			return true
		}
		// A fresh, confident command preempts the stale question. Remember
		// the dropped question briefly so an explicit Skip tap afterwards
		// still resolves instead of dying.
		if parsed.Intent != nlu.IntentUnknown && parsed.Intent != nlu.IntentConfirm && parsed.Confidence >= 0.6 {
			vc.rememberClarify(ctx, c)
			return false
		}
		// Digits are an answer attempt for THIS customer: a 10-digit number
		// (tolerating a leading 0 or 91) attaches to the pending contact and
		// goes straight to the confirmation card. Anything shorter is not
		// usable yet, so ask again in context instead of dropping the name.
		// The latest turn always wins: if the newest digits alone are valid,
		// they replace a poisoned accumulation rather than appending to it.
		if runs := nlu.PhoneDigitRuns(text); runs != "" || nlu.HasSpokenNumber(text) {
			if p, ok := normalizePhoneDigits(runs); ok {
				c.Customer.Phone = p
				vc.proposeCustomerRecord(ctx, c.Customer, nil, c.Source)
				return true
			}
			combined := c.Digits + runs
			if p, ok := normalizePhoneDigits(combined); ok {
				c.Customer.Phone = p
				vc.proposeCustomerRecord(ctx, c.Customer, nil, c.Source)
				return true
			}
			c.Digits = combined
			if len(combined) > 12 {
				c.Digits = runs
			}
			c.Attempts++
			if err := vc.storeClarify(ctx, c); err == nil {
				vc.askCustomerPhoneRetry(c)
				return true
			}
		}
		// Anything else is not an answer: drop the question (remembered
		// briefly for an explicit Skip) and let the turn be processed
		// normally as the latest command.
		vc.rememberClarify(ctx, c)
		return false

	case "amount_mode":
		if mode, ok := parseModeAnswer(text); ok {
			vc.applyAmountMode(ctx, c, mode, source)
			return true
		}
		vc.rememberClarify(ctx, c)
		return false
	case "line_price":
		if isSkipAnswer(text) {
			vc.discard(ctx)
			if d, ok := vc.loadDraft(ctx); ok && len(d.Lines) > 0 {
				vc.sendDraft(ctx, d)
			}
			return true
		}
		words := voiceWords(text)
		if p, ok := nlu.ParseStock(words); ok && p.QtyBase > 0 && (p.AmountPaise > 0 || p.RatePaise > 0 || p.TotalPaise > 0) {
			if strings.TrimSpace(p.ItemName) == "" {
				p.ItemName = c.Stock.ItemName
			}
			vc.addInvoiceLine(ctx, *p, source)
			return true
		}
		if amount := nlu.FindPriceAmount(words); amount > 0 {
			nd := c.Stock
			nd.AmountPaise = amount
			if mode, ok := parseModeAnswer(text); ok {
				nd.AmountMode = mode
				if mode == "rate" {
					nd.RatePaise = amount
				} else {
					nd.TotalPaise = amount
				}
			}
			vc.addInvoiceLine(ctx, nd, source)
			return true
		}
		if parsed.Intent != nlu.IntentUnknown && parsed.Intent != nlu.IntentConfirm &&
			parsed.Intent != nlu.IntentStockAdd && parsed.Intent != nlu.IntentStockAdjust &&
			parsed.Confidence >= 0.6 {
			vc.rememberClarify(ctx, c)
			return false
		}
		if nlu.HasSpokenNumber(text) {
			c.Attempts++
			if err := vc.storeClarify(ctx, c); err == nil {
				vc.askLinePrice(ctx, invoiceDraft{}, c.Stock)
				return true
			}
		}
		vc.rememberClarify(ctx, c)
		return false

	case "stock_qty":
		if isSkipAnswer(text) {
			vc.discard(ctx)
			return true
		}
		words := voiceWords(text)
		if d, ok := nlu.ParseStock(words); ok && d.QtyBase > 0 {
			vc.commitStockQty(ctx, c, *d, source)
			return true
		}
		// A unit-less answer ("dus") with a known catalogue unit parses as
		// "dus kilo" — the owner should not have to repeat the unit the
		// shop already tracks.
		if item, _, err := vc.matchItemByName(ctx, c.Stock.ItemName); err == nil && item != nil && item.Unit != "" {
			withUnit := append(append([]string{}, words...), strings.ToLower(item.Unit))
			if d, ok := nlu.ParseStock(withUnit); ok && d.QtyBase > 0 {
				vc.commitStockQty(ctx, c, *d, source)
				return true
			}
		}
		// An item-only answer ("wheat") while the quantity is already
		// known fills the name and commits. Digit-free is required so a
		// quantity correction still parses as a quantity above.
		if (c.Stock.QtyBase > 0 || c.Stock.Qty > 0) && !nlu.HasSpokenNumber(text) {
			if nm := nlu.ParseStockName(words); nm != "" {
				d := c.Stock
				d.ItemName = nm
				vc.commitStockQty(ctx, c, d, source)
				return true
			}
		}
		// A confident non-stock command preempts the question; the latest
		// thing said always wins.
		if parsed.Intent != nlu.IntentUnknown && parsed.Intent != nlu.IntentConfirm &&
			parsed.Intent != nlu.IntentStockAdd && parsed.Intent != nlu.IntentStockAdjust &&
			parsed.Confidence >= 0.6 {
			vc.rememberClarify(ctx, c)
			return false
		}
		if nlu.HasSpokenNumber(text) {
			c.Attempts++
			if err := vc.storeClarify(ctx, c); err == nil {
				vc.sendStockQtyCard(c)
				return true
			}
		}
		vc.rememberClarify(ctx, c)
		return false
	}
	return false
}

// voiceWords splits a turn the same way the deterministic parser does.
func voiceWords(text string) []string {
	clean := strings.ToLower(strings.TrimSpace(text))
	for _, p := range []string{",", ".", "!", "?", ";", ":", "\"", "'"} {
		clean = strings.ReplaceAll(clean, p, " ")
	}
	return strings.Fields(clean)
}

// isSkipAnswer reports the "no phone / later / skip" answers to a phone
// question, in English and Hindi.
func isSkipAnswer(text string) bool {
	lower := strings.ToLower(strings.TrimSpace(text))
	return lower == "no" || strings.HasPrefix(lower, "no ") || lower == "nahi" ||
		lower == "nahin" || strings.Contains(lower, "skip") ||
		strings.Contains(lower, "no phone") || strings.Contains(lower, "later") ||
		strings.Contains(lower, "नहीं")
}

// handleOption resolves an explicit option tap (Skip / rate / total). Unlike
// spoken text, a tap always wins: it applies to the live clarification, or to
// a recently dropped one, and never becomes a new command on its own.
func (vc *voiceConn) handleOption(ctx context.Context, id string) {
	vc.h.log.Info("option tap", "id", id, "session", vc.sessionID)
	if vc.debug {
		defer func() {
			vc.sendDebug(ctx, "option:"+id, "", "", nlu.Result{Intent: nlu.IntentUnknown}, "option", "explicit option tap")
		}()
	}
	id = strings.ToLower(strings.TrimSpace(id))
	c, ok := vc.peekClarify(ctx)
	vc.h.log.Info("option peek", "found", ok, "kind", c.Kind, "has_customer", c.Customer != nil)
	if !ok {
		c, ok = vc.takeLastClarify(ctx)
		vc.h.log.Info("option last", "found", ok, "kind", c.Kind)
	}
	if ok {
		switch c.Kind {
		case "customer_phone":
			if id == "skip" && c.Customer != nil {
				_ = vc.h.rdb.Del(ctx, vc.clarifyKey()).Err()
				c.Customer.Phone = ""
				vc.proposeCustomerRecord(ctx, c.Customer, nil, c.Source)
				return
			}
		case "amount_mode":
			if id == "rate" || id == "total" {
				_ = vc.h.rdb.Del(ctx, vc.clarifyKey()).Err()
				vc.applyAmountMode(ctx, c, id, "typed")
				return
			}
		}
	}
	// Unknown option or nothing pending: treat the id as typed text so options
	// like "cash" still start a walk-in bill.
	if id == "" {
		return
	}
	vc.turnStarted = time.Now()
	vc.process(ctx, id, "typed")
}

// applyAmountMode resolves a rate-vs-total ambiguity for stock and invoice lines.
func (vc *voiceConn) applyAmountMode(ctx context.Context, c pendingClarify, mode, source string) {
	d := c.Stock
	d.AmountMode = mode
	if mode == "rate" {
		d.RatePaise = d.AmountPaise
	} else {
		d.TotalPaise = d.AmountPaise
	}
	if c.Target == "invoice" {
		vc.addInvoiceLine(ctx, d, source)
	} else {
		vc.proposeStock(ctx, d, source)
	}
}

// sendDebug emits one structured snapshot per turn when the client asked for
// debug mode (#debug in the URL). It shows every stage: audio in, STT out,
// parser in/out, LLM in/out, and the page context.
func (vc *voiceConn) sendDebug(ctx context.Context, text, raw, refined string, p nlu.Result, clarifyKind, note string) {
	_ = ctx
	msg := map[string]any{
		"type":    "debug",
		"turn_id": vc.turnID,
		"audio": map[string]any{
			"bytes":  vc.audioBytes,
			"ms":     vc.audioBytes / 32,
			"format": "pcm16 mono 16kHz",
			"note":   "binary frames sent over this socket before utterance_end",
		},
		"stt": map[string]any{
			"provider": vc.sttProvider,
			"model":    vc.h.modes.STT.Model,
			"ms":       vc.sttMs,
			"raw":      raw,
		},
		"parser": map[string]any{
			"input":      text,
			"intent":     string(p.Intent),
			"confidence": p.Confidence,
		},
		"llm": map[string]any{
			"calls":         vc.llmCalls,
			"refine_model":  vc.h.cfg.LLMRefineModel,
			"extract_model": vc.h.cfg.LLMModel,
			"refine_ms":     vc.refineMs,
			"extract_ms":    vc.extractMs,
			"refined":       refined,
			"used_refine":   vc.refineMs > 0,
			"used_extract":  vc.extractMs > 0,
		},
		"context": map[string]any{
			"page":     vc.context.Page,
			"customer": vc.context.CustomerName,
			"item":     vc.context.ItemName,
			"invoice":  vc.context.InvoiceID.Hex(),
		},
		"clarify": clarifyKind,
		"note":    note,
	}
	_ = vc.send(msg)
}

func (vc *voiceConn) supportsLanguage(language string) bool {
	for _, l := range vc.h.modes.STT.Languages {
		if stt.NormalizeLanguage(l) == language {
			return true
		}
	}
	return false
}

func (vc *voiceConn) process(ctx context.Context, text, source string) {
	var dbgParse = nlu.Result{Intent: nlu.IntentUnknown}
	var dbgClarify, dbgNote string
	if vc.debug {
		defer func() {
			vc.sendDebug(ctx, text, "", "", dbgParse, dbgClarify, dbgNote)
		}()
	}
	// A pending clarifying question is answered first — unless this turn is
	// itself a fresh command. The latest thing the owner said always wins: a
	// new command drops the stale question instead of being swallowed by it.
	if c, ok := vc.takeClarify(ctx); ok {
		dbgClarify = c.Kind
		if vc.answerClarify(ctx, c, text, source) {
			dbgNote = "consumed as clarification answer"
			return
		}
		dbgNote = "stale clarification dropped; latest command wins"
	}

	parseStart := time.Now()
	p := nlu.Parse(text)
	if vc.context.ItemID != primitive.NilObjectID && p.Intent == nlu.IntentUnknown && strings.TrimSpace(vc.context.ItemName) != "" {
		if contextual := nlu.Parse(vc.context.ItemName + " " + text); contextual.Intent == nlu.IntentStockAdd || contextual.Intent == nlu.IntentStockAdjust {
			p = contextual
		}
	}

	// The rules are deterministic and fast. Only ask the model when they fail
	// or are unsure; the model's money fields are validated in ai.Extract so a
	// hallucinated amount cannot reach a bill.
	if (p.Intent == nlu.IntentUnknown || p.Confidence < 0.6) && vc.h.llm != nil && vc.h.llm.Available() && vc.llmCalls < 2 {
		extractStart := time.Now()
		vc.llmCalls++
		if extracted, err := vc.h.llm.Extract(ctx, text, vc.language, vc.turnContextBrief()); err != nil {
			vc.h.log.Warn("llm extract failed", "err", err, "turn", vc.turnID)
		} else if extracted != nil && extracted.Intent != nlu.IntentUnknown &&
			extracted.Confidence >= 0.5 && extracted.Confidence >= p.Confidence {
			p = *extracted
		}
		vc.extractMs = time.Since(extractStart).Milliseconds()
	}

	vc.applyContext(&p)
	dbgParse = p

	turnStart := vc.turnStarted
	if turnStart.IsZero() {
		turnStart = parseStart
	}
	vc.h.log.Info("turn",
		"source", source,
		"intent", string(p.Intent),
		"confidence", p.Confidence,
		"language", vc.language,
		"parse_ms", time.Since(parseStart).Milliseconds(),
		"extract_ms", vc.extractMs,
		"llm_calls", vc.llmCalls,
		"stt_provider", vc.sttProvider,
		"stt_model", vc.h.modes.STT.Model,
		"stt_ms", vc.sttMs,
		"total_ms", time.Since(turnStart).Milliseconds(),
		"session", vc.sessionID,
	)

	switch p.Intent {
	case nlu.IntentNoteCreate:
		vc.createContextNote(ctx, p.Note)
		return
	case nlu.IntentConfirm:
		vc.confirm(ctx, "")
		return
	case nlu.IntentDeny:
		vc.discard(ctx)
		return
	case nlu.IntentCancel:
		vc.clearDraft(ctx)
		vc.discard(ctx)
		return
	case nlu.IntentInvoiceFinalize:
		// "bus" with a confirmation card on screen confirms it; otherwise
		// it finalizes the open draft into a card.
		if _, err := vc.loadProposal(ctx); err == nil {
			vc.confirm(ctx, "")
		} else {
			vc.finalizeInvoice(ctx, source)
		}
		return
	case nlu.IntentInvoiceStart:
		if p.Invoice != nil {
			vc.startInvoice(ctx, *p.Invoice, source)
		}
		return
	case nlu.IntentPaymentRecord:
		if p.Payment != nil {
			vc.proposePayment(ctx, *p.Payment, source)
		}
		return
	case nlu.IntentLedgerQuery:
		if p.Ledger != nil {
			vc.answerBalance(ctx, *p.Ledger)
		}
		return
	case nlu.IntentSalesQuery:
		if p.Query != nil {
			vc.answerSales(ctx, p.Query.Period)
		}
		return
	case nlu.IntentStockQuery:
		if p.Query != nil {
			vc.answerStock(ctx, p.Query.ItemName)
		}
		return
	case nlu.IntentLowStockQuery:
		vc.answerLowStock(ctx)
		return
	}

	// With a bill open, a bare line belongs to the bill unless the owner
	// explicitly says "stock".
	if _, ok := vc.loadDraft(ctx); ok && p.Stock != nil && !hasStockCue(text) &&
		(p.Intent == nlu.IntentStockAdd || p.Intent == nlu.IntentStockAdjust) {
		vc.addInvoiceLine(ctx, *p.Stock, source)
		return
	}

	switch p.Intent {
	case nlu.IntentCustomerDelete:
		vc.startDelete(ctx, p.Delete, source)
		return

	case nlu.IntentItemDelete:
		vc.startItemDelete(ctx, p.ItemDel, source)
		return

	case nlu.IntentInvoiceVoid:
		vc.startInvoiceVoid(ctx, p.InvVoid, source)
		return

	case nlu.IntentPaymentVoid:
		vc.startPaymentVoid(ctx, p.PayVoid, source)
		return

	case nlu.IntentCustomerCreate:
		vc.proposeCustomer(ctx, p, source)

	case nlu.IntentStockAdd, nlu.IntentStockAdjust:
		if p.Stock == nil {
			vc.fail("PARSE_FAILED", "स्टॉक की जानकारी समझ नहीं आई।", "Could not read the stock details.", true)
			return
		}
		if p.Stock.QtyBase <= 0 && p.Stock.Qty <= 0 {
			// "Create a stock of wheat": the item is known, the quantity
			// is not. Ask for it in context instead of failing.
			vc.askStockQty(ctx, *p.Stock, source)
			return
		}
		if strings.TrimSpace(p.Stock.ItemName) == "" {
			// Quantity without an item ("10 kilo"): ask which item.
			vc.askStockQty(ctx, *p.Stock, source)
			return
		}
		vc.proposeStock(ctx, *p.Stock, source)

	default:
		vc.clarifyEscalating(ctx,
			"समझ नहीं आया। ग्राहक जोड़िए, स्टॉक बोलिए, या बिल बनाइए — जैसे “राकेश का बिल बनाओ”।",
			"I didn't catch that. Add a customer, say stock, or start a bill.",
			[]any{})
	}
}

func (vc *voiceConn) resolveContext(ctx context.Context, in *clientContext) resolvedContext {
	out := resolvedContext{}
	if in == nil || vc.business == nil {
		return out
	}
	out.Page = in.Page
	if id, err := primitive.ObjectIDFromHex(in.CustomerID); err == nil {
		if customer, err := vc.h.repo.CustomerByID(ctx, vc.business.ID, id); err == nil {
			out.CustomerID = customer.ID
			out.CustomerName = customer.Name
		}
	}
	if id, err := primitive.ObjectIDFromHex(in.InvoiceID); err == nil {
		if invoice, err := vc.h.repo.InvoiceByID(ctx, vc.business.ID, id); err == nil {
			out.InvoiceID = invoice.ID
			if out.CustomerID == primitive.NilObjectID {
				out.CustomerID = invoice.CustomerID
				out.CustomerName = invoice.CustomerSnapshot.Name
			}
		}
	}
	if id, err := primitive.ObjectIDFromHex(in.ItemID); err == nil {
		if item, err := vc.h.repo.ItemByID(ctx, vc.business.ID, id); err == nil {
			out.ItemID = item.ID
			out.ItemName = item.Name
		}
	}
	return out
}

func (vc *voiceConn) applyContext(p *nlu.Result) {
	if vc.context.CustomerName == "" {
		return
	}
	// Fill only what the owner did NOT say. Overwriting a spoken name with
	// the page customer is how a bill lands on the wrong person.
	switch p.Intent {
	case nlu.IntentPaymentRecord:
		if p.Payment != nil && strings.TrimSpace(p.Payment.CustomerName) == "" {
			p.Payment.CustomerName = vc.context.CustomerName
		}
	case nlu.IntentInvoiceStart:
		if p.Invoice != nil && !p.Invoice.Walkin && strings.TrimSpace(p.Invoice.CustomerName) == "" {
			p.Invoice.CustomerName = vc.context.CustomerName
		}
	case nlu.IntentLedgerQuery:
		if p.Ledger != nil && strings.TrimSpace(p.Ledger.CustomerName) == "" {
			p.Ledger.CustomerName = vc.context.CustomerName
		}
	case nlu.IntentStockQuery:
		if p.Query != nil && strings.TrimSpace(p.Query.ItemName) == "" && vc.context.ItemName != "" {
			p.Query.ItemName = vc.context.ItemName
		}
	case nlu.IntentCustomerDelete:
		if p.Delete != nil && strings.TrimSpace(p.Delete.CustomerName) == "" && vc.context.CustomerName != "" {
			p.Delete.CustomerName = vc.context.CustomerName
		}
	case nlu.IntentInvoiceVoid:
		if p.InvVoid != nil && strings.TrimSpace(p.InvVoid.CustomerName) == "" && vc.context.CustomerName != "" {
			p.InvVoid.CustomerName = vc.context.CustomerName
		}
	case nlu.IntentPaymentVoid:
		if p.PayVoid != nil && strings.TrimSpace(p.PayVoid.CustomerName) == "" && vc.context.CustomerName != "" {
			p.PayVoid.CustomerName = vc.context.CustomerName
		}
	case nlu.IntentItemDelete:
		if p.ItemDel != nil && strings.TrimSpace(p.ItemDel.ItemName) == "" && vc.context.ItemName != "" {
			p.ItemDel.ItemName = vc.context.ItemName
		}
	}
}

func (vc *voiceConn) createContextNote(ctx context.Context, body string) {
	body = strings.TrimSpace(body)
	if body == "" {
		vc.fail("EMPTY_NOTE", "नोट खाली है।", "The note is empty.", true)
		return
	}
	if vc.context.CustomerID == primitive.NilObjectID {
		vc.clarifyEscalating(ctx,
			"पहले किसी ग्राहक का पेज खोलिए, फिर नोट बोलिए।",
			"Open a customer first, then say the note.", []any{})
		return
	}
	note, err := vc.h.repo.CreateNote(ctx, &models.Note{
		ID:         primitive.NewObjectID(),
		BusinessID: vc.business.ID,
		CustomerID: vc.context.CustomerID,
		Body:       body,
		CreatedBy:  vc.user.ID,
		CreatedVia: "voice",
	})
	if err != nil {
		vc.h.log.Error("voice note", "err", err)
		vc.fail("INTERNAL", "नोट सेव नहीं हो पाया।", "Could not save the note.", true)
		return
	}
	_ = vc.send(map[string]any{
		"type":        "committed",
		"proposal_id": "",
		"entity": map[string]any{
			"kind": "note", "id": note.ID.Hex(), "name": vc.context.CustomerName,
		},
		"message_hi": "नोट सेव हो गया।",
		"message_en": "Note saved for " + vc.context.CustomerName + ".",
	})
}

func hasStockCue(text string) bool {
	t := strings.ToLower(text)
	for _, c := range []string{
		"stock", "maal", "aaya", "aayi", "opening", "shuruaati", "kharab", "expire",
		"waste", "adjust", "स्टॉक", "माल", "आया", "खराब", "शुरुआती",
	} {
		if strings.Contains(t, c) {
			return true
		}
	}
	return false
}

func (vc *voiceConn) proposeCustomer(ctx context.Context, p nlu.Result, source string) {
	if p.Customer == nil {
		vc.fail("PARSE_FAILED", "ग्राहक की जानकारी समझ नहीं आई।", "Could not read the customer details.", true)
		return
	}

	if strings.TrimSpace(p.Customer.Phone) == "" {
		c := pendingClarify{Kind: "customer_phone", Customer: p.Customer, Source: source}
		if err := vc.storeClarify(ctx, c); err == nil {
			vc.askCustomerPhone(c, 0)
			return
		}
	}

	warnings := make([]string, 0, 3)
	if p.Confidence < 0.6 {
		warnings = append(warnings, "low_confidence")
	}
	warnings = append(warnings, vc.similarNameWarning(ctx, p.Customer.Name)...)
	vc.proposeCustomerRecord(ctx, p.Customer, warnings, source)
}

// proposeCustomerRecord builds the confirmation card directly. Unlike
// proposeCustomer it never asks for a phone number: callers use it when the
// phone question is already resolved (answered, skipped, or split across
// turns).
func (vc *voiceConn) proposeCustomerRecord(ctx context.Context, draft *nlu.CustomerDraft, warnings []string, source string) {
	if strings.TrimSpace(draft.Phone) == "" {
		warnings = append(warnings, "no_phone")
	}
	prop := proposal{
		ID:        randomID(),
		Intent:    "customer.create",
		Customer:  draft,
		Warnings:  warnings,
		Source:    source,
		CreatedAt: time.Now().UTC(),
	}
	if err := vc.storeProposal(ctx, prop); err != nil {
		vc.h.log.Error("store proposal", "err", err)
		vc.fail("INTERNAL", "सेव नहीं कर पाए। फिर कोशिश करें।", "Could not prepare the record.", true)
		return
	}
	vc.sendProposal(prop)
}

// startDelete resolves a "delete customer" command. Deletion always goes
// through a confirmation card; nothing is removed by speaking alone. A
// customer with bills, payments or ledger entries is refused — history is
// append-only, so void or reconcile first.
func (vc *voiceConn) startDelete(ctx context.Context, del *nlu.CustomerDelete, source string) {
	name := ""
	if del != nil {
		name = strings.TrimSpace(del.CustomerName)
	}
	if name == "" {
		vc.fail("MISSING_CUSTOMER",
			"किस ग्राहक को हटाना है? नाम बोलिए।",
			"Which customer should I delete? Say the name.", true)
		return
	}
	customer, candidates, err := vc.matchCustomer(ctx, name)
	if err != nil {
		vc.h.log.Error("match customer for delete", "err", err)
		vc.fail("INTERNAL", "ग्राहक नहीं ढूँढ पाए।", "Could not look up the customer.", true)
		return
	}
	if customer == nil {
		if len(candidates) > 1 {
			names := make([]string, 0, 2)
			for i := 0; i < len(candidates) && i < 2; i++ {
				names = append(names, candidates[i].Name)
			}
			vc.fail("CUSTOMER_AMBIGUOUS",
				"कौन से "+name+"? "+strings.Join(names, ", या ")+"?",
				"Which "+name+"? "+strings.Join(names, " or ")+"?", true)
			return
		}
		// A bare "delete wheat" parses as a customer delete for
		// compatibility. Before giving up, check the stock catalogue: the
		// owner most likely meant the item.
		if item, _, err := vc.matchItemByName(ctx, name); err == nil && item != nil {
			vc.startItemDeleteFor(ctx, *item, source)
			return
		}
		vc.fail("CUSTOMER_NOT_FOUND",
			name+" नाम का ग्राहक नहीं मिला।",
			"No customer named "+name+".", true)
		return
	}
	invoices, payments, ledger, err := vc.h.repo.CustomerHistory(ctx, vc.business.ID, customer.ID)
	if err != nil {
		vc.h.log.Error("customer history for delete", "err", err)
		vc.fail("INTERNAL", "जाँच नहीं हो पाई।", "Could not check the customer.", true)
		return
	}
	if invoices+payments+ledger > 0 {
		vc.fail("CUSTOMER_HAS_HISTORY",
			fmt.Sprintf("%s के बिल या पेमेंट हैं। पहले उन्हें हटाइए/void कीजिए — हिसाब कभी डिलीट नहीं होता।", customer.Name),
			fmt.Sprintf("%s has bills or payments. Void them first — history is never deleted.", customer.Name), false)
		return
	}
	prop := proposal{
		ID:         randomID(),
		Intent:     "customer.delete",
		Customer:   &nlu.CustomerDraft{Name: customer.Name},
		CustomerID: customer.ID.Hex(),
		Warnings:   []string{"destructive"},
		Source:     source,
		CreatedAt:  time.Now().UTC(),
	}
	if err := vc.storeProposal(ctx, prop); err != nil {
		vc.h.log.Error("store delete proposal", "err", err)
		vc.fail("INTERNAL", "सेव नहीं कर पाए। फिर कोशिश करें।", "Could not prepare the record.", true)
		return
	}
	vc.sendProposal(prop)
}

// matchItemByName resolves a spoken item name against the catalogue.
func (vc *voiceConn) matchItemByName(ctx context.Context, name string) (*models.Item, []models.Item, error) {
	items, err := vc.h.repo.ListItems(ctx, vc.business.ID, 500)
	if err != nil {
		return nil, nil, err
	}
	item, candidates := matchItem(items, name)
	return item, candidates, nil
}

// startItemDelete resolves a "delete wheat / remove item chawal" command.
// Like customers, an item with bills or sales is refused: sold stock is
// history, not clutter.
func (vc *voiceConn) startItemDelete(ctx context.Context, del *nlu.ItemDelete, source string) {
	name := ""
	if del != nil {
		name = strings.TrimSpace(del.ItemName)
	}
	if name == "" {
		if vc.context.ItemName != "" {
			name = vc.context.ItemName
		} else {
			vc.fail("MISSING_ITEM",
				"कौन सा आइटम हटाना है? नाम बोलिए।",
				"Which item should I delete? Say the name.", true)
			return
		}
	}
	item, candidates, err := vc.matchItemByName(ctx, name)
	if err != nil {
		vc.h.log.Error("match item for delete", "err", err)
		vc.fail("INTERNAL", "स्टॉक नहीं ढूँढ पाए।", "Could not look up the item.", true)
		return
	}
	if item == nil {
		if len(candidates) > 1 {
			names := make([]string, 0, 2)
			for i := 0; i < len(candidates) && i < 2; i++ {
				names = append(names, candidates[i].Name)
			}
			vc.fail("ITEM_AMBIGUOUS",
				"कौन सा आइटम? "+strings.Join(names, ", या ")+"?",
				"Which item? "+strings.Join(names, " or ")+"?", true)
			return
		}
		vc.fail("ITEM_NOT_FOUND",
			name+" स्टॉक में नहीं है।",
			"No item named "+name+".", true)
		return
	}
	vc.startItemDeleteFor(ctx, *item, source)
}

func (vc *voiceConn) startItemDeleteFor(ctx context.Context, item models.Item, source string) {
	if blocked, err := vc.h.repo.ItemHasHistory(ctx, vc.business.ID, item.ID); err != nil {
		vc.h.log.Error("item history for delete", "err", err)
		vc.fail("INTERNAL", "जाँच नहीं हो पाई।", "Could not check the item.", true)
		return
	} else if blocked {
		vc.fail("ITEM_HAS_HISTORY",
			fmt.Sprintf("%s के बिल या बिक्री हैं — बिका हुआ स्टॉक डिलीट नहीं होता।", item.Name),
			fmt.Sprintf("%s has bills or sales — sold stock is never deleted.", item.Name), false)
		return
	}
	prop := proposal{
		ID:        randomID(),
		Intent:    "item.delete",
		ItemID:    item.ID.Hex(),
		ItemName:  item.Name,
		Warnings:  []string{"destructive"},
		Source:    source,
		CreatedAt: time.Now().UTC(),
	}
	if err := vc.storeProposal(ctx, prop); err != nil {
		vc.h.log.Error("store item delete proposal", "err", err)
		vc.fail("INTERNAL", "सेव नहीं कर पाए। फिर कोशिश करें।", "Could not prepare the record.", true)
		return
	}
	vc.sendProposal(prop)
}

// startInvoiceVoid resolves a "void bill / delete Sham's bill" command to a
// saved, still-unpaid bill. Only unpaid bills can be voided; the stock and
// the receivable are reversed, nothing is erased.
func (vc *voiceConn) startInvoiceVoid(ctx context.Context, v *nlu.InvoiceVoid, source string) {
	// "void this bill" on the bill's own page.
	if (v == nil || (strings.TrimSpace(v.CustomerName) == "" && strings.TrimSpace(v.Number) == "")) &&
		vc.context.InvoiceID != primitive.NilObjectID {
		if inv, err := vc.h.repo.InvoiceByID(ctx, vc.business.ID, vc.context.InvoiceID); err == nil {
			vc.proposeInvoiceVoid(ctx, inv, source)
			return
		}
	}
	name := ""
	number := ""
	if v != nil {
		name = strings.TrimSpace(v.CustomerName)
		number = strings.TrimSpace(v.Number)
	}
	invoices, err := vc.h.repo.ListInvoices(ctx, vc.business.ID, 500)
	if err != nil {
		vc.h.log.Error("list invoices for void", "err", err)
		vc.fail("INTERNAL", "बिल नहीं ढूँढ पाए।", "Could not look up the bills.", true)
		return
	}
	var match *models.Invoice
	if number != "" {
		for i := range invoices {
			if invoices[i].Status != "void" && strings.HasSuffix(strings.ToLower(invoices[i].Number), strings.ToLower(number)) {
				match = &invoices[i]
				break
			}
		}
		if match == nil {
			vc.fail("NOT_FOUND",
				"यह बिल नहीं मिला।",
				"No bill matching "+number+".", true)
			return
		}
	} else if name != "" {
		customer, _, err := vc.matchCustomer(ctx, name)
		if err != nil {
			vc.h.log.Error("match customer for void", "err", err)
			vc.fail("INTERNAL", "ग्राहक नहीं ढूँढ पाए।", "Could not look up the customer.", true)
			return
		}
		if customer == nil {
			vc.fail("CUSTOMER_NOT_FOUND",
				name+" नाम का ग्राहक नहीं मिला।",
				"No customer named "+name+".", true)
			return
		}
		for i := range invoices {
			if invoices[i].Status != "void" && invoices[i].CustomerID == customer.ID {
				if match == nil || invoices[i].IssuedAt.After(match.IssuedAt) {
					match = &invoices[i]
				}
			}
		}
		if match == nil {
			vc.fail("NOT_FOUND",
				fmt.Sprintf("%s का कोई चालू बिल नहीं है।", customer.Name),
				fmt.Sprintf("%s has no active bills.", customer.Name), true)
			return
		}
	} else {
		vc.fail("MISSING_BILL",
			"कौन सा बिल void करना है? ग्राहक का नाम या बिल नंबर बोलिए।",
			"Which bill should I void? Say the customer or the bill number.", true)
		return
	}
	vc.proposeInvoiceVoid(ctx, match, source)
}

func (vc *voiceConn) proposeInvoiceVoid(ctx context.Context, inv *models.Invoice, source string) {
	if inv.Status == "void" || inv.PaidPaise != 0 {
		vc.fail("NOT_VOIDABLE", "सिर्फ बिना पेमेंट वाला बिल void हो सकता है।",
			"Only unpaid bills can be voided.", false)
		return
	}
	ip := &invoiceProposal{
		CustomerID:   inv.CustomerID.Hex(),
		CustomerName: inv.CustomerSnapshot.Name,
		TotalPaise:   inv.TotalPaise,
	}
	prop := proposal{
		ID:        randomID(),
		Intent:    "invoice.void",
		Invoice:   ip,
		InvoiceID: inv.ID.Hex(),
		Warnings:  []string{"destructive"},
		Source:    source,
		CreatedAt: time.Now().UTC(),
	}
	if err := vc.storeProposal(ctx, prop); err != nil {
		vc.h.log.Error("store invoice void proposal", "err", err)
		vc.fail("INTERNAL", "सेव नहीं कर पाए। फिर कोशिश करें।", "Could not prepare the record.", true)
		return
	}
	vc.sendProposal(prop)
}

// startPaymentVoid resolves a "void Sham's 500 payment" command to the latest
// matching receipt. Voiding reverses the ledger and restores the dues.
func (vc *voiceConn) startPaymentVoid(ctx context.Context, v *nlu.PaymentVoid, source string) {
	name := ""
	var amount int64
	if v != nil {
		name = strings.TrimSpace(v.CustomerName)
		amount = v.AmountPaise
	}
	if name == "" {
		if vc.context.CustomerName != "" {
			name = vc.context.CustomerName
		} else {
			vc.fail("MISSING_CUSTOMER",
				"किसकी पेमेंट void करनी है? ग्राहक का नाम बोलिए।",
				"Whose payment should I void? Say the customer.", true)
			return
		}
	}
	customer, candidates, err := vc.matchCustomer(ctx, name)
	if err != nil {
		vc.h.log.Error("match customer for payment void", "err", err)
		vc.fail("INTERNAL", "ग्राहक नहीं ढूँढ पाए।", "Could not look up the customer.", true)
		return
	}
	if customer == nil {
		if len(candidates) > 1 {
			vc.fail("CUSTOMER_AMBIGUOUS",
				"कौन से "+name+"?",
				"Which "+name+"?", true)
			return
		}
		vc.fail("CUSTOMER_NOT_FOUND",
			name+" नाम का ग्राहक नहीं मिला।",
			"No customer named "+name+".", true)
		return
	}
	payments, err := vc.h.repo.ListPayments(ctx, vc.business.ID, 200)
	if err != nil {
		vc.h.log.Error("list payments for void", "err", err)
		vc.fail("INTERNAL", "पेमेंट नहीं ढूँढ पाए।", "Could not look up the payments.", true)
		return
	}
	var match *models.Payment
	for i := range payments {
		p := &payments[i]
		if p.CustomerID != customer.ID || p.Voided {
			continue
		}
		if amount > 0 && p.AmountPaise != amount {
			continue
		}
		if match == nil || p.ReceivedAt.After(match.ReceivedAt) {
			match = p
		}
	}
	if match == nil {
		vc.fail("NOT_FOUND",
			fmt.Sprintf("%s की कोई ऐसी पेमेंट नहीं मिली।", customer.Name),
			fmt.Sprintf("No such payment from %s.", customer.Name), true)
		return
	}
	pp := &paymentProposal{
		CustomerName: customer.Name,
		AmountPaise:  match.AmountPaise,
		Allocations:  []paymentAllocationPreview{},
	}
	prop := proposal{
		ID:        randomID(),
		Intent:    "payment.void",
		Payment:   pp,
		PaymentID: match.ID.Hex(),
		Warnings:  []string{"destructive"},
		Source:    source,
		CreatedAt: time.Now().UTC(),
	}
	if err := vc.storeProposal(ctx, prop); err != nil {
		vc.h.log.Error("store payment void proposal", "err", err)
		vc.fail("INTERNAL", "सेव नहीं कर पाए। फिर कोशिश करें।", "Could not prepare the record.", true)
		return
	}
	vc.sendProposal(prop)
}

// similarNameWarning stops a mishearing from becoming a permanent duplicate:
// if "Sham" is heard but "Shyam" already exists, say so on the card before
// anything is saved. The owner still decides.
func (vc *voiceConn) similarNameWarning(ctx context.Context, name string) []string {
	if vc.business == nil {
		return nil
	}
	existing, err := vc.h.repo.ListCustomers(ctx, vc.business.ID, 500)
	if err != nil {
		return nil
	}
	heard := normalize(strings.TrimSpace(name))
	for i := range existing {
		if normalize(existing[i].Name) == heard {
			return nil
		}
		if phoneticClose(heard, existing[i].NameNormalized) {
			return []string{"Sounds like existing customer " + existing[i].Name + " — check spelling before confirming"}
		}
	}
	return nil
}

func (vc *voiceConn) askCustomerPhone(c pendingClarify, attempts int) {
	name := "this customer"
	if c.Customer != nil && strings.TrimSpace(c.Customer.Name) != "" {
		name = c.Customer.Name
	}
	_ = vc.send(map[string]any{
		"type":        "clarify",
		"question_hi": fmt.Sprintf("%s का फ़ोन नंबर क्या है? नंबर बोलिए, या “छोड़िए” कहिए।", name),
		"question_en": fmt.Sprintf("What is %s's phone number? Say the number, or say skip.", name),
		"options": []any{
			map[string]any{"id": "skip", "label_hi": "छोड़िए", "label_en": "Skip"},
		},
		"attempts": attempts,
	})
}

// askStockQty asks for the missing quantity of a known item. When a bill
// draft is open the line will belong to it; otherwise it becomes a stock
// card. The item name stays in context across turns.
func (vc *voiceConn) askStockQty(ctx context.Context, d nlu.StockDraft, source string) {
	target := "stock"
	if _, ok := vc.loadDraft(ctx); ok {
		target = "invoice"
	}
	c := pendingClarify{
		Kind: "stock_qty", Stock: d, Source: source, Target: target,
		CreatedAt: time.Now().UTC(),
	}
	if err := vc.storeClarify(ctx, c); err != nil {
		vc.h.log.Error("store clarify", "err", err)
	}
	vc.sendStockQtyCard(c)
}

func (vc *voiceConn) sendStockQtyCard(c pendingClarify) {
	name := strings.TrimSpace(c.Stock.ItemName)
	hasQty := c.Stock.QtyBase > 0 || c.Stock.Qty > 0
	hi, en := "कौन सा आइटम, और कितना? जैसे “10 किलो गेहूँ” बोलिए।",
		"Which item, and how much? Say something like \"10 kilo wheat\"."
	switch {
	case name != "" && !hasQty:
		hi = fmt.Sprintf("%s कितना आया? मात्रा बोलिए — जैसे “10 किलो”।", name)
		en = fmt.Sprintf("How much %s? Say the quantity, like \"10 kilo\".", name)
	case name == "" && hasQty:
		qty := c.Stock.QtyBase
		if qty <= 0 {
			qty = c.Stock.Qty
		}
		hi = fmt.Sprintf("%s kis cheez ka hai? Item ka naam boliye.", formatQty(qty))
		en = fmt.Sprintf("What item is %s of? Say the item name.", formatQty(qty))
	}
	_ = vc.send(map[string]any{
		"type":        "clarify",
		"question_hi": hi,
		"question_en": en,
		"options":     []any{},
		"attempts":    c.Attempts,
	})
}

// commitStockQty routes an answered quantity: to the open bill draft when the
// question was asked with one open, otherwise to a stock card.
func (vc *voiceConn) commitStockQty(ctx context.Context, c pendingClarify, d nlu.StockDraft, source string) {
	if strings.TrimSpace(d.ItemName) == "" {
		d.ItemName = c.Stock.ItemName
	}
	if d.QtyBase <= 0 && d.Qty <= 0 {
		d.Qty, d.QtyBase, d.Unit, d.SpokenUnit = c.Stock.Qty, c.Stock.QtyBase, c.Stock.Unit, c.Stock.SpokenUnit
	}
	if strings.TrimSpace(d.ItemName) == "" || (d.QtyBase <= 0 && d.Qty <= 0) {
		if err := vc.storeClarify(ctx, c); err == nil {
			vc.sendStockQtyCard(c)
		}
		return
	}
	if c.Target == "invoice" {
		if _, ok := vc.loadDraft(ctx); ok {
			vc.addInvoiceLine(ctx, d, source)
			return
		}
	}
	vc.proposeStock(ctx, d, source)
}

// askCustomerPhoneRetry re-asks after an unusable number while keeping the
// pending customer in context. It never gives up on its own: only a valid
// number, Skip, Cancel, or a fresh command ends the question.
func (vc *voiceConn) askCustomerPhoneRetry(c pendingClarify) {
	name := "this customer"
	if c.Customer != nil && strings.TrimSpace(c.Customer.Name) != "" {
		name = c.Customer.Name
	}
	_ = vc.send(map[string]any{
		"type":        "clarify",
		"question_hi": fmt.Sprintf("%s का नंबर समझ नहीं आया। 10 अंक का नंबर फिर बोलिए, या “छोड़िए” कहिए।", name),
		"question_en": fmt.Sprintf("I didn't catch %s's number. Say the 10-digit number again, or say skip.", name),
		"options": []any{
			map[string]any{"id": "skip", "label_hi": "छोड़िए", "label_en": "Skip"},
		},
		"attempts": c.Attempts,
	})
}

// normalizePhoneDigits accepts the 10-digit mobile number with its two
// common spoken prefixes: a leading 0 (11 digits) or 91 (12 digits).
func normalizePhoneDigits(d string) (string, bool) {
	if len(d) == 11 && d[0] == '0' {
		d = d[1:]
	}
	if len(d) == 12 && strings.HasPrefix(d, "91") {
		d = d[2:]
	}
	if len(d) == 10 && d[0] >= '6' && d[0] <= '9' {
		return d, true
	}
	return "", false
}

func (vc *voiceConn) sendProposal(p proposal) {
	vc.resetFailure(context.Background())
	msg := map[string]any{
		"type":            "proposal",
		"proposal_id":     p.ID,
		"intent":          p.Intent,
		"warnings":        p.Warnings,
		"source":          p.Source,
		"expires_in_secs": int(turnTTL.Seconds()),
	}

	switch {
	case p.Customer != nil && p.Intent == "customer.delete":
		msg["record"] = p.Customer
		msg["readback_hi"] = fmt.Sprintf("%s को हमेशा के लिए हटाएँ?", p.Customer.Name)
		msg["readback_en"] = fmt.Sprintf("Delete %s permanently?", p.Customer.Name)
	case p.Intent == "item.delete":
		msg["record"] = map[string]any{"item": p.ItemName, "name": p.ItemName}
		msg["readback_hi"] = fmt.Sprintf("%s को स्टॉक से हमेशा के लिए हटाएँ?", p.ItemName)
		msg["readback_en"] = fmt.Sprintf("Delete %s from stock permanently?", p.ItemName)
	case p.Intent == "invoice.void" && p.Invoice != nil:
		safe := *p.Invoice
		safe.IdempotencyKey = ""
		msg["record"] = &safe
		msg["readback_hi"] = fmt.Sprintf("%s का %s बिल void करें? स्टॉक वापस आ जाएगा।", safe.CustomerName, formatINR(safe.TotalPaise))
		msg["readback_en"] = fmt.Sprintf("Void %s's %s bill? Stock will be restored.", safe.CustomerName, formatINR(safe.TotalPaise))
	case p.Intent == "payment.void" && p.Payment != nil:
		msg["record"] = p.Payment
		msg["readback_hi"] = fmt.Sprintf("%s की %s पेमेंट void करें?", p.Payment.CustomerName, formatINR(p.Payment.AmountPaise))
		msg["readback_en"] = fmt.Sprintf("Void the %s payment from %s?", formatINR(p.Payment.AmountPaise), p.Payment.CustomerName)
	case p.Customer != nil:
		msg["record"] = p.Customer
		msg["readback_hi"] = readbackHI(*p.Customer)
		msg["readback_en"] = readbackEN(*p.Customer)
	case p.Payment != nil:
		msg["record"] = p.Payment
		msg["readback_hi"] = readbackPayment(*p.Payment)
		msg["readback_en"] = readbackPayment(*p.Payment)
	case p.Invoice != nil:
		// The idempotency key must survive the Redis round-trip, but it is not
		// part of the client-facing record.
		safe := *p.Invoice
		safe.IdempotencyKey = ""
		msg["record"] = &safe
		msg["readback_hi"] = readbackInvoice(*p.Invoice)
		msg["readback_en"] = readbackInvoice(*p.Invoice)
	case p.Stock != nil:
		d := p.Stock
		msg["record"] = map[string]any{
			"item":        d.ItemName,
			"qty":         d.QtyBase,
			"unit":        d.Unit,
			"amount_mode": d.AmountMode,
			"rate_paise":  d.RatePaise,
			"total_paise": d.TotalPaise,
			"new_item":    p.NewItem,
			"opening":     d.Opening,
		}
		msg["readback_hi"] = readbackStockHI(*d)
		msg["readback_en"] = readbackStockEN(*d)
	default:
		vc.fail("INTERNAL", "रिकॉर्ड नहीं बन पाया।", "Could not build the record.", true)
		return
	}

	_ = vc.send(msg)
}

func (vc *voiceConn) confirm(ctx context.Context, proposalID string) {
	key := vc.turnKey()
	raw, err := vc.h.rdb.GetDel(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		// "theek hai / okay" with an open bill but no card yet: build the
		// card instead of dying. Committing still takes a second yes.
		if d, ok := vc.loadDraft(ctx); ok && len(d.Lines) > 0 {
			vc.finalizeInvoice(ctx, "voice")
			return
		}
		vc.fail("PROPOSAL_EXPIRED", "यह जानकारी पुरानी हो गई। फिर से बोलिए।", "That record expired. Say it again.", true)
		return
	}
	if err != nil {
		vc.h.log.Error("load proposal", "err", err)
		vc.fail("INTERNAL", "सेव नहीं कर पाए।", "Could not save.", true)
		return
	}

	var p proposal
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		vc.fail("INTERNAL", "सेव नहीं कर पाए।", "Could not save.", true)
		return
	}
	// A commit ends the turn: no stale question may survive it.
	_ = vc.h.rdb.Del(ctx, vc.clarifyKey()).Err()
	if proposalID != "" && proposalID != p.ID {
		vc.fail("PROPOSAL_MISMATCH", "कुछ बदल गया। फिर से बोलिए।", "That record changed. Try again.", true)
		return
	}

	via := p.Source
	if via == "" {
		via = "voice"
	}

	switch p.Intent {
	case "customer.create":
		if p.Customer == nil {
			vc.fail("INTERNAL", "रिकॉर्ड नहीं मिला।", "The record was missing.", true)
			return
		}
		c, err := vc.h.commitCustomer(ctx, vc.business.ID, *p.Customer, via, 0)
		if err != nil {
			switch {
			case errors.Is(err, errCustomerExists):
				vc.fail("DUPLICATE", "इस नंबर का ग्राहक पहले से है।", "A customer with that phone already exists.", false)
			case errors.Is(err, errInvalidPhone):
				vc.fail("INVALID_PHONE", "नंबर सही नहीं लगा। फिर बोलिए।", "That phone number doesn't look right.", true)
			case errors.Is(err, errCustomerNeedsField):
				vc.fail("MISSING_FIELD", "नाम या नंबर में से कुछ तो चाहिए।", "A name or phone number is required.", true)
			default:
				vc.h.log.Error("commit customer", "err", err)
				vc.fail("INTERNAL", "सेव नहीं कर पाए। आपका डेटा सुरक्षित है।", "Could not save. Your data is safe.", true)
			}
			return
		}
		_ = vc.send(map[string]any{
			"type":        "committed",
			"proposal_id": p.ID,
			"entity":      map[string]any{"kind": "customer", "id": c.ID.Hex(), "name": c.Name},
			"message_hi":  fmt.Sprintf("%s सेव हो गया।", c.Name),
			"message_en":  fmt.Sprintf("%s saved.", c.Name),
		})

	case "customer.delete":
		if p.CustomerID == "" {
			vc.fail("INTERNAL", "रिकॉर्ड नहीं मिला।", "The record was missing.", true)
			return
		}
		customerID, err := primitive.ObjectIDFromHex(p.CustomerID)
		if err != nil {
			vc.fail("INTERNAL", "रिकॉर्ड नहीं मिला।", "The record was missing.", true)
			return
		}
		invoices, payments, ledger, err := vc.h.repo.CustomerHistory(ctx, vc.business.ID, customerID)
		if err != nil {
			vc.h.log.Error("customer history at confirm", "err", err)
			vc.fail("INTERNAL", "जाँच नहीं हो पाई।", "Could not check the customer.", true)
			return
		}
		if invoices+payments+ledger > 0 {
			vc.fail("CUSTOMER_HAS_HISTORY",
				"इस ग्राहक के बिल या पेमेंट आ गए हैं। पहले उन्हें हटाइए/void कीजिए।",
				"This customer now has bills or payments. Void them first.", false)
			return
		}
		name := ""
		if p.Customer != nil {
			name = p.Customer.Name
		}
		if err := vc.h.repo.DeleteCustomer(ctx, vc.business.ID, customerID); err != nil {
			if errors.Is(err, repo.ErrNotFound) {
				vc.fail("CUSTOMER_NOT_FOUND", "ग्राहक नहीं मिला।", "Customer not found.", true)
				return
			}
			vc.h.log.Error("delete customer", "err", err)
			vc.fail("INTERNAL", "डिलीट नहीं हो पाया। आपका डेटा सुरक्षित है।", "Could not delete. Your data is safe.", true)
			return
		}
		_ = vc.send(map[string]any{
			"type":        "committed",
			"proposal_id": p.ID,
			"entity":      map[string]any{"kind": "customer", "id": customerID.Hex(), "name": name},
			"message_hi":  fmt.Sprintf("%s हटा दिया गया।", name),
			"message_en":  fmt.Sprintf("%s deleted.", name),
		})

	case "item.delete":
		if p.ItemID == "" {
			vc.fail("INTERNAL", "रिकॉर्ड नहीं मिला।", "The record was missing.", true)
			return
		}
		itemID, err := primitive.ObjectIDFromHex(p.ItemID)
		if err != nil {
			vc.fail("INTERNAL", "रिकॉर्ड नहीं मिला।", "The record was missing.", true)
			return
		}
		if err := vc.h.repo.DeleteItem(ctx, vc.business.ID, itemID); err != nil {
			if errors.Is(err, repo.ErrNotFound) {
				vc.fail("NOT_FOUND", "यह आइटम नहीं मिला।", "That item no longer exists.", true)
				return
			}
			if errors.Is(err, repo.ErrItemHasHistory) {
				vc.fail("ITEM_HAS_HISTORY",
					"इस आइटम के बिल या बिक्री हैं। पहले वह हिसाब निपटाइए — बिका हुआ स्टॉक डिलीट नहीं होता।",
					"This item has bills or sales. Clear those first — sold stock is never deleted.", false)
				return
			}
			vc.h.log.Error("delete item", "err", err)
			vc.fail("INTERNAL", "डिलीट नहीं हो पाया। आपका डेटा सुरक्षित है।", "Could not delete. Your data is safe.", true)
			return
		}
		_ = vc.send(map[string]any{
			"type":        "committed",
			"proposal_id": p.ID,
			"entity":      map[string]any{"kind": "item", "id": itemID.Hex(), "name": p.ItemName},
			"message_hi":  fmt.Sprintf("%s हटा दिया गया।", p.ItemName),
			"message_en":  fmt.Sprintf("%s deleted.", p.ItemName),
		})

	case "invoice.void":
		if p.InvoiceID == "" {
			vc.fail("INTERNAL", "रिकॉर्ड नहीं मिला।", "The record was missing.", true)
			return
		}
		invoiceID, err := primitive.ObjectIDFromHex(p.InvoiceID)
		if err != nil {
			vc.fail("INTERNAL", "रिकॉर्ड नहीं मिला।", "The record was missing.", true)
			return
		}
		inv, err := vc.h.repo.VoidInvoice(ctx, vc.business.ID, invoiceID, "voice void", vc.user.ID)
		if err != nil {
			if errors.Is(err, repo.ErrNotFound) {
				vc.fail("NOT_FOUND", "यह बिल नहीं मिला।", "That bill no longer exists.", true)
				return
			}
			if errors.Is(err, repo.ErrInvoiceNotVoidable) {
				vc.fail("NOT_VOIDABLE", "सिर्फ बिना पेमेंट वाला बिल void हो सकता है।",
					"Only unpaid bills can be voided.", false)
				return
			}
			vc.h.log.Error("void invoice", "err", err)
			vc.fail("INTERNAL", "void नहीं हो पाया। आपका डेटा सुरक्षित है।", "Could not void. Your data is safe.", true)
			return
		}
		_ = vc.send(map[string]any{
			"type":        "committed",
			"proposal_id": p.ID,
			"entity":      map[string]any{"kind": "invoice", "id": inv.ID.Hex(), "number": inv.Number},
			"message_hi":  fmt.Sprintf("बिल %s void हो गया। स्टॉक वापस आ गया।", inv.Number),
			"message_en":  fmt.Sprintf("Bill %s voided. Stock restored.", inv.Number),
		})

	case "payment.void":
		if p.PaymentID == "" {
			vc.fail("INTERNAL", "रिकॉर्ड नहीं मिला।", "The record was missing.", true)
			return
		}
		paymentID, err := primitive.ObjectIDFromHex(p.PaymentID)
		if err != nil {
			vc.fail("INTERNAL", "रिकॉर्ड नहीं मिला।", "The record was missing.", true)
			return
		}
		pay, err := vc.h.repo.VoidPayment(ctx, vc.business.ID, paymentID, vc.user.ID)
		if err != nil {
			if errors.Is(err, repo.ErrNotFound) {
				vc.fail("NOT_FOUND", "यह पेमेंट नहीं मिली।", "That payment no longer exists.", true)
				return
			}
			if errors.Is(err, repo.ErrPaymentVoided) {
				vc.fail("ALREADY_VOID", "यह पेमेंट पहले ही void है।", "That payment is already void.", false)
				return
			}
			vc.h.log.Error("void payment", "err", err)
			vc.fail("INTERNAL", "void नहीं हो पाया। आपका डेटा सुरक्षित है।", "Could not void. Your data is safe.", true)
			return
		}
		_ = vc.send(map[string]any{
			"type":        "committed",
			"proposal_id": p.ID,
			"entity":      map[string]any{"kind": "payment", "id": pay.ID.Hex()},
			"message_hi":  fmt.Sprintf("%s की पेमेंट void हो गई।", formatINR(pay.AmountPaise)),
			"message_en":  fmt.Sprintf("Payment of %s voided.", formatINR(pay.AmountPaise)),
		})

	case "payment.record":
		if p.Payment == nil {
			vc.fail("INTERNAL", "भुगतान नहीं मिला।", "The payment was missing.", true)
			return
		}
		pay, err := vc.commitPayment(ctx, *p.Payment)
		if err != nil {
			vc.h.log.Error("commit payment", "err", err)
			vc.fail("INTERNAL", "भुगतान सेव नहीं हो पाया। आपका डेटा सुरक्षित है।", "Could not save the payment.", true)
			return
		}
		after := p.Payment.BalanceAfter
		var hi, en string
		switch {
		case after > 0:
			hi = fmt.Sprintf("%s जमा हो गया। बाकी %s है।", formatINR(p.Payment.AmountPaise), formatINR(after))
			en = fmt.Sprintf("Payment of %s recorded. %s still due.", formatINR(p.Payment.AmountPaise), formatINR(after))
		case after == 0:
			hi = "पूरा हिसाब हो गया।"
			en = "Paid in full."
		default:
			hi = fmt.Sprintf("%s जमा हो गया। %s एडवांस है।", formatINR(p.Payment.AmountPaise), formatINR(-after))
			en = fmt.Sprintf("Payment recorded. %s is now an advance.", formatINR(-after))
		}
		_ = vc.send(map[string]any{
			"type":          "committed",
			"proposal_id":   p.ID,
			"entity":        map[string]any{"kind": "payment", "id": pay.ID.Hex()},
			"balance_paise": after,
			"message_hi":    hi,
			"message_en":    en,
		})

	case "invoice.create":
		if p.Invoice == nil {
			vc.fail("INTERNAL", "बिल नहीं मिला।", "The bill was missing.", true)
			return
		}
		inv, err := vc.commitInvoice(ctx, *p.Invoice)
		if err != nil {
			switch {
			case errors.Is(err, repo.ErrInsufficientStock):
				vc.fail("INSUFFICIENT_STOCK", "किसी आइटम का स्टॉक कम है।", "Not enough stock for one of the items.", true)
			case errors.Is(err, errInvoiceCustomer):
				vc.fail("INVALID_CUSTOMER", "ग्राहक सही नहीं है।", "The customer is invalid.", true)
			default:
				vc.h.log.Error("commit invoice", "err", err)
				vc.fail("INTERNAL", "बिल सेव नहीं हो पाया। आपका डेटा सुरक्षित है।", "Could not save the bill. Your data is safe.", true)
			}
			return
		}
		vc.clearDraft(ctx)
		_ = vc.send(map[string]any{
			"type":        "committed",
			"proposal_id": p.ID,
			"entity":      map[string]any{"kind": "invoice", "id": inv.ID.Hex(), "number": inv.Number},
			"total_paise": inv.TotalPaise,
			"pdf_url":     "/invoices/" + inv.ID.Hex(),
			"message_hi":  fmt.Sprintf("बिल %s बन गया।", inv.Number),
			"message_en":  fmt.Sprintf("Invoice %s created.", inv.Number),
		})

	case "stock.add", "stock.adjust":
		item, _, err := vc.commitStockProposal(ctx, p)
		if err != nil {
			switch {
			case errors.Is(err, errInsufficientStock):
				vc.fail("INSUFFICIENT_STOCK", "इतना स्टॉक नहीं है।", "That would take stock below zero.", true)
			case errors.Is(err, errStockInvalid), errors.Is(err, errUnitMismatch):
				vc.fail("INVALID_STOCK", "स्टॉक की जानकारी सही नहीं है।", "That stock entry isn't valid.", true)
			case errors.Is(err, repo.ErrNotFound):
				vc.fail("NOT_FOUND", "यह आइटम नहीं मिला। फिर बोलिए।", "That item no longer exists.", true)
			default:
				vc.h.log.Error("commit stock", "err", err)
				vc.fail("INTERNAL", "सेव नहीं कर पाए। आपका डेटा सुरक्षित है।", "Could not save. Your data is safe.", true)
			}
			return
		}
		_ = vc.send(map[string]any{
			"type":        "committed",
			"proposal_id": p.ID,
			"entity":      map[string]any{"kind": "item", "id": item.ID.Hex(), "name": item.Name},
			"qty":         item.QtyOnHand,
			"unit":        item.Unit,
			"message_hi":  fmt.Sprintf("%s अब %s %s है।", item.Name, formatQty(item.QtyOnHand), item.Unit),
			"message_en":  fmt.Sprintf("%s now has %s %s.", item.Name, formatQty(item.QtyOnHand), item.Unit),
		})

	default:
		vc.fail("INTERNAL", "कुछ गड़बड़ हो गई।", "Something went wrong.", true)
	}
}

func (vc *voiceConn) discard(ctx context.Context) {
	_ = vc.h.rdb.Del(ctx, vc.turnKey(), vc.clarifyKey()).Err()
	_ = vc.send(map[string]any{"type": "listening", "turn_id": vc.turnID})
}

func (vc *voiceConn) sendReady() {
	businessName := ""
	if vc.business != nil {
		businessName = vc.business.Name
	}
	_ = vc.send(map[string]any{
		"type":             "ready",
		"session_id":       vc.sessionID,
		"mode":             vc.h.modes,
		"silent_mode":      vc.h.modes.SilentMode(),
		"business":         map[string]any{"name": businessName},
		"languages":        vc.h.modes.STT.Languages,
		"default_language": vc.h.modes.STT.DefaultLanguage,
		"refine":           vc.h.cfg.LLMRefine && vc.h.llm != nil && vc.h.llm.Available(),
	})
}

func (vc *voiceConn) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return vc.ws.Write(ctx, websocket.MessageText, b)
}

func (vc *voiceConn) fail(code, hi, en string, retryable bool) {
	_ = vc.send(map[string]any{
		"type":       "error",
		"code":       code,
		"message_hi": hi,
		"message_en": en,
		"retryable":  retryable,
	})
}

func (vc *voiceConn) turnKey() string {
	return fmt.Sprintf("turn:%s:%s", vc.user.ID.Hex(), vc.sessionID)
}

func (vc *voiceConn) storeProposal(ctx context.Context, p proposal) error {
	// The client calls .includes() on warnings: a nil slice serializes as
	// JSON null and unmounts the voice page. Every card carries an array.
	if p.Warnings == nil {
		p.Warnings = []string{}
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return vc.h.rdb.Set(ctx, vc.turnKey(), b, turnTTL).Err()
}

func (vc *voiceConn) loadProposal(ctx context.Context) (proposal, error) {
	raw, err := vc.h.rdb.Get(ctx, vc.turnKey()).Bytes()
	if err != nil {
		return proposal{}, err
	}
	var p proposal
	if err := json.Unmarshal(raw, &p); err != nil {
		return proposal{}, err
	}
	return p, nil
}

func pcm16(b []byte) []int16 {
	n := len(b) / 2
	out := make([]int16, n)
	for i := 0; i < n; i++ {
		out[i] = int16(binary.LittleEndian.Uint16(b[i*2:]))
	}
	return out
}

func randomID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

var hindiDigits = []string{"शून्य", "एक", "दो", "तीन", "चार", "पाँच", "छह", "सात", "आठ", "नौ"}

func readbackHI(d nlu.CustomerDraft) string {
	parts := make([]string, 0, 2)
	if d.Name != "" {
		parts = append(parts, d.Name)
	}
	if d.Phone != "" {
		digits := make([]string, 0, len(d.Phone))
		for _, r := range d.Phone {
			if r >= '0' && r <= '9' {
				digits = append(digits, hindiDigits[r-'0'])
			}
		}
		parts = append(parts, strings.Join(digits, " "))
	}
	return strings.Join(parts, ", ")
}

func readbackEN(d nlu.CustomerDraft) string {
	parts := make([]string, 0, 2)
	if d.Name != "" {
		parts = append(parts, d.Name)
	}
	if d.Phone != "" {
		p := d.Phone
		if len(p) == 10 {
			p = p[:5] + " " + p[5:]
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, ", ")
}

func readbackPayment(pp paymentProposal) string {
	if pp.AdvancePaise > 0 {
		return fmt.Sprintf("%s से %s, बाकी %s, %s एडवांस",
			pp.CustomerName, formatINR(pp.AmountPaise), formatINR(max64(pp.BalanceAfter, 0)),
			formatINR(pp.AdvancePaise))
	}
	return fmt.Sprintf("%s से %s जमा, बाकी %s",
		pp.CustomerName, formatINR(pp.AmountPaise), formatINR(max64(pp.BalanceAfter, 0)))
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func (vc *voiceConn) failureKey() string {
	return fmt.Sprintf("fails:%s:%s", vc.user.ID.Hex(), vc.sessionID)
}

func (vc *voiceConn) bumpFailure(ctx context.Context) int {
	n, err := vc.h.rdb.Incr(ctx, vc.failureKey()).Result()
	if err != nil {
		return 1
	}
	if n == 1 {
		_ = vc.h.rdb.Expire(ctx, vc.failureKey(), 10*time.Minute).Err()
	}
	return int(n)
}

func (vc *voiceConn) resetFailure(ctx context.Context) {
	_ = vc.h.rdb.Del(ctx, vc.failureKey()).Err()
}

// failEscalating adds the two-strike counter. After two consecutive failures the
// UI opens the type-in panel, so a user is never trapped in a voice loop.
func (vc *voiceConn) failEscalating(ctx context.Context, code, hi, en string, retryable bool) {
	attempts := vc.bumpFailure(ctx)
	_ = vc.send(map[string]any{
		"type": "error", "code": code, "message_hi": hi, "message_en": en,
		"retryable": retryable, "attempts": attempts, "escalate": attempts >= 2,
	})
}

func (vc *voiceConn) clarifyEscalating(ctx context.Context, hi, en string, options []any) {
	attempts := vc.bumpFailure(ctx)
	_ = vc.send(map[string]any{
		"type": "clarify", "question_hi": hi, "question_en": en, "options": options,
		"attempts": attempts, "escalate": attempts >= 2,
	})
}
