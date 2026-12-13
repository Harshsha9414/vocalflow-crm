package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"vocalflow/api/internal/stt"

	"vocalflow/api/internal/models"
	"vocalflow/api/internal/voice"
)

// newGatewaySessionID identifies a conversational session. The id is returned to
// the client in the `ready` frame so a reconnect can resume the same draft.
func newGatewaySessionID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "vox-fallback"
	}
	return "vox_" + hex.EncodeToString(b[:])
}

// gatewayKeyterms is the vocabulary the streaming recogniser should prefer: the
// shop's own items and customers plus the staple words, capped at what Sarvam
// accepts (50). It is pushed once per session because keyterms are
// connection-scoped and cannot be refreshed mid-stream.
func (h *Handlers) gatewayKeyterms(ctx context.Context, business *models.Business) []string {
	terms := make([]string, 0, 64)
	terms = append(terms, baseKeyterms...)
	if business == nil {
		return capTerms(terms, 50)
	}
	if items, err := h.repo.ListItems(ctx, business.ID, 40); err == nil {
		for _, it := range items {
			terms = append(terms, it.Name)
		}
	}
	if customers, err := h.repo.ListCustomers(ctx, business.ID, 20); err == nil {
		for _, c := range customers {
			terms = append(terms, c.Name)
		}
	}
	return capTerms(terms, 50)
}

func capTerms(terms []string, max int) []string {
	seen := make(map[string]struct{}, len(terms))
	out := make([]string, 0, max)
	for _, t := range terms {
		if t == "" {
			continue
		}
		key := t
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, t)
		if len(out) >= max {
			break
		}
	}
	return out
}

// Compile-time proof that the gateway keeps its contract with the voice package.
var _ = voice.DefaultFinalGap

// claimVoiceSession resumes a client-supplied session id only when it belongs to
// the authenticated user, and otherwise issues a fresh one. Ownership lives in
// Redis for the same 30 minutes as the draft, so a reconnecting socket keeps its
// draft without letting another user guess an id and take over a session.
func (h *Handlers) claimVoiceSession(ctx context.Context, requested, userID string) string {
	if h.rdb == nil {
		return newGatewaySessionID()
	}
	for attempt := 0; attempt < 3; attempt++ {
		if requested == "" {
			requested = newGatewaySessionID()
		}
		key := "voice:owner:" + requested
		created, err := h.rdb.SetNX(ctx, key, userID, 12*time.Hour).Result()
		if err != nil {
			h.log.Warn("voice: session ownership store unavailable", "err", err)
			return newGatewaySessionID()
		}
		if created {
			return requested
		}
		owner, err := h.rdb.Get(ctx, key).Result()
		if err == nil && owner == userID {
			_ = h.rdb.Expire(ctx, key, 12*time.Hour).Err()
			return requested
		}
		requested = "" // not ours: issue and claim a fresh id
	}
	return newGatewaySessionID()
}

func gatewayLanguage(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case stt.LanguageEnglish, stt.LanguageHindi, stt.LanguageHinglish:
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return stt.LanguageHinglish
	}
}

// gatewayWS is the sole voice socket: authenticated, origin-checked, and served by
// the full-duplex gateway.
func (h *Handlers) gatewayWS(w http.ResponseWriter, r *http.Request) {
	uid, ok := userIDFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "Sign in to continue.", nil)
		return
	}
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
	if user.BusinessID != nil {
		business, _ = h.repo.BusinessByID(r.Context(), *user.BusinessID)
	}

	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // origin checked above
		CompressionMode:    websocket.CompressionDisabled,
	})
	if err != nil {
		return
	}
	defer ws.CloseNow()

	info := voice.SessionInfo{
		SessionID: h.claimVoiceSession(r.Context(), r.URL.Query().Get("session_id"), user.ID.Hex()),
		UserID:    user.ID.Hex(),
		Language:  gatewayLanguage(r.URL.Query().Get("language")),
		Keyterms:  h.gatewayKeyterms(r.Context(), business),
		Dictation: r.URL.Query().Get("mode") == "dictation",
		// The lock is read once, at socket open. Settings reloads the page
		// after enabling or disabling so a live socket never carries a
		// stale flag.
		RequireSpeakerVerification: user.VoiceVerificationEnabled,
	}
	if business != nil {
		info.BusinessID = business.ID.Hex()
	}
	_ = h.gateway.Serve(r.Context(), ws, info)
}
