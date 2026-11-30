package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson/primitive"

	"vocalflow/api/internal/models"
	"vocalflow/api/internal/nlu"
	"vocalflow/api/internal/repo"
)

var (
	errStockInvalid      = errors.New("stock quantity or amount is not valid")
	errInsufficientStock = errors.New("that would take stock below zero")
	errUnitMismatch      = errors.New("unit does not match the item")
)

type pendingClarify struct {
	Kind     string             `json:"kind"`
	Target   string             `json:"target,omitempty"`
	Stock    nlu.StockDraft     `json:"stock"`
	Customer *nlu.CustomerDraft `json:"customer,omitempty"`
	Source   string             `json:"source,omitempty"`
	Attempts int                `json:"attempts,omitempty"`
	// Digits accumulates a phone number spoken across turns ("nine eight"
	// ... "seven six ...") so a split answer still attaches.
	Digits    string    `json:"digits,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

func (vc *voiceConn) clarifyKey() string {
	return fmt.Sprintf("clarify:%s:%s", vc.user.ID.Hex(), vc.sessionID)
}

func (vc *voiceConn) storeClarify(ctx context.Context, c pendingClarify) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return vc.h.rdb.Set(ctx, vc.clarifyKey(), b, 5*time.Minute).Err()
}

func (vc *voiceConn) takeClarify(ctx context.Context) (pendingClarify, bool) {
	raw, err := vc.h.rdb.GetDel(ctx, vc.clarifyKey()).Bytes()
	if err != nil {
		return pendingClarify{}, false
	}
	var c pendingClarify
	if json.Unmarshal(raw, &c) != nil {
		return pendingClarify{}, false
	}
	return c, true
}

func (vc *voiceConn) proposeStock(ctx context.Context, d nlu.StockDraft, source string) {
	items, err := vc.h.repo.ListItems(ctx, vc.business.ID, 500)
	if err != nil {
		vc.h.log.Error("list items", "err", err)
		vc.fail("INTERNAL", "स्टॉक नहीं पढ़ पाए।", "Could not read stock.", true)
		return
	}

	item, candidates := matchItem(items, d.ItemName)
	newItem := item == nil

	if newItem && len(candidates) > 1 {
		names := make([]string, 0, 2)
		for i := 0; i < len(candidates) && i < 2; i++ {
			names = append(names, candidates[i].Name)
		}
		vc.fail("ITEM_AMBIGUOUS",
			"कौन सा आइटम? "+strings.Join(names, ", या ")+"?",
			"Which item? "+strings.Join(names, " or ")+"?", true)
		return
	}

	if !newItem {
		switch {
		case item.Unit == d.Unit:
			// already base
		case item.PackLabel != "" && strings.EqualFold(d.SpokenUnit, item.PackLabel):
			d.QtyBase = d.Qty * item.PackSize
		default:
			vc.fail("UNIT_MISMATCH",
				fmt.Sprintf("%s की इकाई %s है। उसी में बोलिए।", item.Name, item.Unit),
				fmt.Sprintf("%s is tracked in %s.", item.Name, item.Unit), true)
			return
		}
		d.Unit = item.Unit
		d.ItemName = item.Name
	}

	if d.QtyBase <= 0 || d.QtyBase > 1e7 {
		vc.fail("INVALID_QTY", "मात्रा सही नहीं लगी। फिर बोलिए।", "That quantity doesn't look right.", true)
		return
	}

	// The dangerous case: an amount with no cue for per-unit vs total.
	if d.AmountMode == "" && d.AmountPaise > 0 {
		d := d
		if err := vc.storeClarify(ctx, pendingClarify{Kind: "amount_mode", Stock: d, CreatedAt: time.Now().UTC()}); err != nil {
			vc.h.log.Error("store clarify", "err", err)
		}
		asRate := int64(math.Round(float64(d.AmountPaise) * d.QtyBase))
		asTotalRate := int64(math.Round(float64(d.AmountPaise) / d.QtyBase))
		_ = vc.send(map[string]any{
			"type": "clarify",
			"question_hi": fmt.Sprintf("%s प्रति %s (कुल %s), या कुल %s?",
				formatINR(d.AmountPaise), d.Unit, formatINR(asRate), formatINR(d.AmountPaise)),
			"question_en": fmt.Sprintf("%s per %s (total %s), or %s in total?",
				formatINR(d.AmountPaise), d.Unit, formatINR(asRate), formatINR(d.AmountPaise)),
			"options": []map[string]string{
				{"id": "rate", "label_hi": "प्रति " + d.Unit, "label_en": "per " + d.Unit},
				{"id": "total", "label_hi": "कुल " + formatINR(d.AmountPaise) + " (" + formatINR(asTotalRate) + "/" + d.Unit + ")", "label_en": "total " + formatINR(d.AmountPaise)},
			},
		})
		return
	}

	rate, total := int64(0), int64(0)
	switch d.AmountMode {
	case "rate":
		rate = d.RatePaise
		if rate == 0 {
			rate = d.AmountPaise
		}
		total = int64(math.Round(float64(rate) * d.QtyBase))
	case "total":
		total = d.TotalPaise
		if total == 0 {
			total = d.AmountPaise
		}
		rate = int64(math.Round(float64(total) / d.QtyBase))
	}

	if total < 0 || total > 1e12 || rate < 0 || rate > 1e10 {
		vc.fail("INVALID_AMOUNT", "रकम सही नहीं लगी। फिर बोलिए।", "That amount doesn't look right.", true)
		return
	}

	d.RatePaise = rate
	d.TotalPaise = total
	d.AmountMode = normalizeMode(d.AmountMode)

	warnings := make([]string, 0, 3)
	if newItem {
		warnings = append(warnings, "new_item")
	}
	if total == 0 {
		warnings = append(warnings, "no_cost")
	}
	if d.UnitKind == "custom" && item == nil {
		warnings = append(warnings, "custom_unit")
	}

	intent := "stock.add"
	if d.Reason == "adjustment" {
		intent = "stock.adjust"
	}

	itemID := ""
	if item != nil {
		itemID = item.ID.Hex()
	}

	prop := proposal{
		ID:        randomID(),
		Intent:    intent,
		Stock:     &d,
		ItemID:    itemID,
		NewItem:   newItem,
		Warnings:  warnings,
		Source:    source,
		CreatedAt: time.Now().UTC(),
	}
	if err := vc.storeProposal(ctx, prop); err != nil {
		vc.h.log.Error("store proposal", "err", err)
		vc.fail("INTERNAL", "सेव नहीं कर पाए।", "Could not prepare the record.", true)
		return
	}
	vc.sendProposal(prop)
}

func normalizeMode(m string) string {
	if m == "" {
		return "none"
	}
	return m
}

func (vc *voiceConn) commitStockProposal(ctx context.Context, p proposal) (*models.Item, *models.StockMovement, error) {
	d := p.Stock
	if d == nil {
		return nil, nil, errStockInvalid
	}

	qty := d.QtyBase
	if qty <= 0 || qty > 1e7 {
		return nil, nil, errStockInvalid
	}

	delta := qty
	if p.Intent == "stock.adjust" {
		delta = -qty
	}

	now := time.Now().UTC()
	mv := &models.StockMovement{
		ID:             primitive.NewObjectID(),
		BusinessID:     vc.business.ID,
		Type:           "purchase",
		QtyDelta:       delta,
		Unit:           d.Unit,
		SpokenUnit:     d.SpokenUnit,
		UnitPricePaise: d.RatePaise,
		TotalPaise:     d.TotalPaise,
		CreatedBy:      vc.user.ID,
		TurnID:         vc.turnID,
		CreatedAt:      now,
	}
	if d.Opening || p.NewItem {
		mv.Type = "opening"
	}
	if p.Intent == "stock.adjust" {
		mv.Type = "adjustment"
		mv.Reason = "adjustment"
	}

	if p.NewItem {
		item := &models.Item{
			ID:                primitive.NewObjectID(),
			BusinessID:        vc.business.ID,
			Name:              titleCaseName(d.ItemName),
			NameNormalized:    normalize(d.ItemName),
			Unit:              d.Unit,
			UnitKind:          d.UnitKind,
			QtyOnHand:         delta,
			LowStockThreshold: 5,
			CostPricePaise:    d.RatePaise,
			GSTRateBP:         d.GSTRateBP,
			CreatedAt:         now,
			UpdatedAt:         now,
		}
		if item.QtyOnHand < 0 {
			return nil, nil, errInsufficientStock
		}
		mv.QtyBefore = 0
		mv.QtyAfter = delta
		if err := vc.h.repo.CreateItemWithMovement(ctx, item, mv); err != nil {
			return nil, nil, err
		}
		return item, mv, nil
	}

	itemID, err := primitive.ObjectIDFromHex(p.ItemID)
	if err != nil {
		return nil, nil, errStockInvalid
	}
	item, err := vc.h.repo.ItemByID(ctx, vc.business.ID, itemID)
	if err != nil {
		return nil, nil, err
	}

	after := item.QtyOnHand + delta
	if after < 0 {
		return nil, nil, errInsufficientStock
	}
	mv.QtyBefore = item.QtyOnHand
	mv.QtyAfter = after

	updated, err := vc.h.repo.ApplyMovement(ctx, vc.business.ID, itemID, delta, mv)
	if err != nil {
		return nil, nil, err
	}
	return updated, mv, nil
}

func (h *Handlers) listItems(w http.ResponseWriter, r *http.Request) {
	uid, ok := userIDFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "Sign in to continue.", nil)
		return
	}
	user, err := h.repo.UserByID(r.Context(), uid)
	if err != nil || user.BusinessID == nil {
		writeError(w, http.StatusConflict, "ONBOARDING_REQUIRED", "Finish onboarding first.", nil)
		return
	}

	items, err := h.repo.ListItems(r.Context(), *user.BusinessID, 500)
	if err != nil {
		h.log.Error("list items", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not load stock.", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// --- matching ------------------------------------------------------------

// stapleAliases maps common transliterations to the catalogue spelling so a
// transliterated turn ("Gheeun") still finds the "Gehu" item. It only covers
// everyday staples; anything else goes through exact/prefix/fuzzy matching.
var stapleAliases = map[string]string{
	"gehun": "gehu", "gheeun": "gehu", "ghehun": "gehu", "गेहूँ": "gehu", "गेहूं": "gehu",
	"chaval": "chawal", "चावल": "chawal",
	"chini": "cheeni", "चीनी": "cheeni",
	"aata": "atta", "आटा": "atta",
	"daal": "dal", "दाल": "dal",
	"tail": "tel", "तेल": "tel",
	"nimak": "namak", "नमक": "namak",
	"masaalas": "masala", "मसाला": "masala",
	"saabun": "sabun", "साबुन": "sabun",
	"chaay": "chai", "चाय": "chai",
	"dood": "doodh", "दूध": "doodh",
}

func canonicalStaple(n string) string {
	if c, ok := stapleAliases[n]; ok {
		return c
	}
	return n
}

func matchItem(items []models.Item, name string) (*models.Item, []models.Item) {
	n := canonicalStaple(normalize(name))
	if n == "" {
		return nil, nil
	}

	for i := range items {
		if items[i].NameNormalized == n || aliasMatch(items[i].Aliases, n) {
			return &items[i], nil
		}
	}

	type scored struct {
		item models.Item
		dist int
	}
	var candidates []scored
	for i := range items {
		d := levenshtein(n, items[i].NameNormalized)
		if d <= 2 || strings.HasPrefix(items[i].NameNormalized, n) || strings.HasPrefix(n, items[i].NameNormalized) ||
			phoneticClose(n, items[i].NameNormalized) {
			candidates = append(candidates, scored{items[i], d})
		}
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	sort.Slice(candidates, func(a, b int) bool { return candidates[a].dist < candidates[b].dist })

	out := make([]models.Item, 0, len(candidates))
	for _, c := range candidates {
		out = append(out, c.item)
	}
	if len(out) == 1 {
		return &out[0], nil
	}
	if out[0].NameNormalized == out[1].NameNormalized {
		return &out[0], nil
	}
	return nil, out
}

func aliasMatch(aliases []string, n string) bool {
	for _, a := range aliases {
		if normalize(a) == n {
			return true
		}
	}
	return false
}

func levenshtein(a, b string) int {
	ar, br := []rune(a), []rune(b)
	if len(ar) == 0 {
		return len(br)
	}
	if len(br) == 0 {
		return len(ar)
	}
	prev := make([]int, len(br)+1)
	cur := make([]int, len(br)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ar); i++ {
		cur[0] = i
		for j := 1; j <= len(br); j++ {
			cost := 1
			if ar[i-1] == br[j-1] {
				cost = 0
			}
			cur[j] = min3(cur[j-1]+1, prev[j]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(br)]
}

func min3(a, b, c int) int {
	if a < b && a < c {
		return a
	}
	if b < c {
		return b
	}
	return c
}

// --- formatting ----------------------------------------------------------

func formatINR(paise int64) string {
	neg := paise < 0
	if neg {
		paise = -paise
	}
	rupees := paise / 100
	frac := paise % 100

	s := strconv.FormatInt(rupees, 10)
	if len(s) > 3 {
		head, tail := s[:len(s)-3], s[len(s)-3:]
		var groups []string
		for len(head) > 2 {
			groups = append([]string{head[len(head)-2:]}, groups...)
			head = head[:len(head)-2]
		}
		if head != "" {
			groups = append([]string{head}, groups...)
		}
		s = strings.Join(groups, ",") + "," + tail
	}
	out := fmt.Sprintf("₹%s.%02d", s, frac)
	if neg {
		return "-" + out
	}
	return out
}

func formatQty(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func titleCaseName(s string) string {
	parts := strings.Fields(s)
	for i, p := range parts {
		r := []rune(p)
		if len(r) == 0 {
			continue
		}
		if r[0] >= 'a' && r[0] <= 'z' {
			r[0] -= 32
		}
		parts[i] = string(r)
	}
	return strings.Join(parts, " ")
}

func parseModeAnswer(text string) (string, bool) {
	t := strings.ToLower(text)
	switch {
	case strings.Contains(t, "total"), strings.Contains(t, "kul"),
		strings.Contains(t, "poore"), strings.Contains(t, "pura"),
		strings.Contains(t, "कुल"), strings.Contains(t, "पूरा"):
		return "total", true
	case strings.Contains(t, "per"), strings.Contains(t, "prati"),
		strings.Contains(t, "rate"), strings.Contains(t, "hisaab"), strings.Contains(t, "hisab"),
		strings.Contains(t, "प्रति"), strings.Contains(t, "हिसाब"):
		return "rate", true
	case strings.Contains(t, "pehla"), strings.Contains(t, "first"):
		return "rate", true
	case strings.Contains(t, "dusra"), strings.Contains(t, "second"):
		return "total", true
	}
	return "", false
}

var _ = repo.ErrNotFound

func readbackStockHI(d nlu.StockDraft) string {
	parts := []string{formatQty(d.QtyBase) + " " + d.Unit + " " + d.ItemName}
	switch {
	case d.AmountMode == "rate" && d.RatePaise > 0:
		parts = append(parts, formatINR(d.RatePaise)+" प्रति "+d.Unit, "कुल "+formatINR(d.TotalPaise))
	case d.AmountMode == "total" && d.TotalPaise > 0:
		parts = append(parts, "कुल "+formatINR(d.TotalPaise))
	}
	return strings.Join(parts, ", ")
}

func readbackStockEN(d nlu.StockDraft) string {
	parts := []string{formatQty(d.QtyBase) + " " + d.Unit + " " + d.ItemName}
	switch {
	case d.AmountMode == "rate" && d.RatePaise > 0:
		parts = append(parts, formatINR(d.RatePaise)+" per "+d.Unit, "total "+formatINR(d.TotalPaise))
	case d.AmountMode == "total" && d.TotalPaise > 0:
		parts = append(parts, "total "+formatINR(d.TotalPaise))
	}
	return strings.Join(parts, ", ")
}

var errInvoiceCustomer = errors.New("invoice customer is invalid")
