package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson/primitive"

	"vocalflow/api/internal/models"
	"vocalflow/api/internal/repo"
	"vocalflow/api/internal/voiceauth"
)

// voiceAuthClient is the slice of the verification service the settings flow
// needs, kept small so handler tests can fake it.
type voiceAuthClient interface {
	Enroll(ctx context.Context, userID string, audio []byte, filename string) (voiceauth.EnrollResult, error)
	Delete(ctx context.Context, userID string) error
}

const (
	maxVoiceEnrollBytes    = 8 << 20
	voiceEnrollRateLimit   = 10
	voiceEnrollRateWindow  = time.Hour
	voiceUnavailableMsg    = "Voice verification is unavailable right now. Try again."
	voiceEnrollRejectedMsg = "That recording could not be used. Please record 10 seconds of your voice and try again."
)

var voiceEnrollExtensions = map[string]bool{
	".wav": true, ".webm": true, ".ogg": true, ".opus": true,
	".mp3": true, ".m4a": true, ".mp4": true,
}

var voiceEnrollMIMEExtensions = map[string]string{
	"audio/webm":  ".webm",
	"audio/ogg":   ".ogg",
	"audio/opus":  ".ogg",
	"audio/wav":   ".wav",
	"audio/x-wav": ".wav",
	"audio/wave":  ".wav",
	"audio/mpeg":  ".mp3",
	"audio/mp3":   ".mp3",
	"audio/mp4":   ".m4a",
	"audio/x-m4a": ".m4a",
	"audio/aac":   ".m4a",
}

// enrollVoice stores the authenticated user's voiceprint. The recording is
// forwarded once to the verification service and never kept by this API; only
// the flag and enrollment time land on the user document.
func (h *Handlers) enrollVoice(w http.ResponseWriter, r *http.Request) {
	uid, ok := userIDFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "Sign in to continue.", nil)
		return
	}
	if h.voiceAuth == nil {
		writeError(w, http.StatusServiceUnavailable, "VOICE_UNAVAILABLE", voiceUnavailableMsg, nil)
		return
	}
	if !h.allowVoiceEnroll(uid.Hex()) {
		writeError(w, http.StatusTooManyRequests, "VOICE_ENROLL_RATE_LIMITED", "Too many attempts. Try again in an hour.", nil)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxVoiceEnrollBytes)
	if err := r.ParseMultipartForm(maxVoiceEnrollBytes); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "That recording is too large.", nil)
			return
		}
		h.fail(w, fieldErr("audio", "Please record your voice and try again."))
		return
	}
	defer r.MultipartForm.RemoveAll()

	file, header, err := r.FormFile("audio")
	if err != nil {
		h.fail(w, fieldErr("audio", "Please record your voice and try again."))
		return
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, maxVoiceEnrollBytes+1))
	if err != nil {
		h.fail(w, fieldErr("audio", "That recording could not be read. Please try again."))
		return
	}
	if len(data) > maxVoiceEnrollBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "That recording is too large.", nil)
		return
	}
	if len(data) == 0 {
		h.fail(w, fieldErr("audio", "Please record your voice and try again."))
		return
	}

	filename, ok := voiceEnrollFilename(header.Filename, header.Header.Get("Content-Type"))
	if !ok {
		h.fail(w, fieldErr("audio", "That recording format isn't supported. Try recording in Chrome."))
		return
	}

	// The user_id always comes from the authenticated session, never from
	// the multipart body.
	res, err := h.voiceAuth.Enroll(r.Context(), uid.Hex(), data, filename)
	if err != nil {
		if errors.Is(err, voiceauth.ErrInvalidAudio) || errors.Is(err, voiceauth.ErrTooShort) {
			detail := voiceauth.DetailOf(err)
			if detail == "" {
				detail = voiceEnrollRejectedMsg
			}
			writeError(w, http.StatusUnprocessableEntity, "VOICE_ENROLLMENT_REJECTED", detail, nil)
			return
		}
		h.log.Warn("voice enroll unavailable", "err", err)
		writeError(w, http.StatusServiceUnavailable, "VOICE_UNAVAILABLE", voiceUnavailableMsg, nil)
		return
	}

	now := time.Now().UTC()
	if err := h.repo.UpdateVoiceEnrollment(r.Context(), uid, true, &now); err != nil {
		h.log.Error("voice enroll save flag", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not save your voice lock. Try again.", nil)
		return
	}
	h.auditVoiceEvent(r.Context(), uid, "voice.enroll", "Voice lock enabled")

	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":         true,
		"enrolled_at":     now,
		"chunks_averaged": res.ChunksAveraged,
	})
}

// disableVoice turns the lock off locally first — so commands work again even
// if the verification service is down — then deletes the stored voiceprint.
func (h *Handlers) disableVoice(w http.ResponseWriter, r *http.Request) {
	uid, ok := userIDFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "Sign in to continue.", nil)
		return
	}

	if _, err := h.repo.UserByID(r.Context(), uid); err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "Session is no longer valid.", nil)
			return
		}
		h.log.Error("disable voice load user", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not load your account.", nil)
		return
	}

	if err := h.repo.UpdateVoiceEnrollment(r.Context(), uid, false, nil); err != nil {
		h.log.Error("disable voice save flag", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not turn off voice lock. Try again.", nil)
		return
	}

	deleted := false
	var warning string
	if h.voiceAuth != nil {
		if err := h.voiceAuth.Delete(r.Context(), uid.Hex()); err != nil {
			h.log.Warn("voice disable delete voiceprint", "err", err)
			warning = "Voice lock is off on this account, but the stored voiceprint could not be deleted right now. Recording again will overwrite it."
		} else {
			deleted = true
		}
	} else {
		warning = "Voice lock is off on this account, but the stored voiceprint could not be deleted right now. Recording again will overwrite it."
	}

	h.auditVoiceEvent(r.Context(), uid, "voice.disable", "Voice lock disabled")

	body := map[string]any{
		"enabled":            false,
		"voiceprint_deleted": deleted,
	}
	if warning != "" {
		body["warning"] = warning
	}
	writeJSON(w, http.StatusOK, body)
}

// auditVoiceEvent writes the business-scoped audit row for a voice-lock
// change. A user with no business has no audit trail to write to, and an
// audit failure never undoes a change that already landed.
func (h *Handlers) auditVoiceEvent(ctx context.Context, uid primitive.ObjectID, action, summary string) {
	user, err := h.repo.UserByID(ctx, uid)
	if err != nil || user.BusinessID == nil {
		return
	}
	if err := h.repo.WriteAudit(ctx, models.AuditEvent{
		BusinessID: *user.BusinessID,
		UserID:     uid,
		Action:     action,
		TargetKind: "user",
		TargetID:   uid,
		Summary:    summary,
		At:         time.Now().UTC(),
	}); err != nil {
		h.log.Warn("voice audit event", "action", action, "err", err)
	}
}

// voiceEnrollFilename keeps only the extension of the upload name (never the
// name itself as a path) and falls back to the MIME type, then .webm.
func voiceEnrollFilename(name, contentType string) (string, bool) {
	ext := strings.ToLower(path.Ext(path.Base(name)))
	if voiceEnrollExtensions[ext] {
		return "enrollment" + ext, true
	}
	mimeType := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	if mapped, ok := voiceEnrollMIMEExtensions[mimeType]; ok {
		return "enrollment" + mapped, true
	}
	if ext == "" {
		return "enrollment.webm", true
	}
	return "", false
}

// allowVoiceEnroll is a soft per-user limiter (10 enrolments an hour) held in
// process memory. It exists to stop a flaky recorder hammering the service,
// not as a security boundary.
func (h *Handlers) allowVoiceEnroll(userID string) bool {
	h.voiceRateMu.Lock()
	defer h.voiceRateMu.Unlock()
	if h.voiceAttempts == nil {
		h.voiceAttempts = map[string][]time.Time{}
	}
	cutoff := time.Now().Add(-voiceEnrollRateWindow)
	attempts := h.voiceAttempts[userID]
	kept := attempts[:0]
	for _, at := range attempts {
		if at.After(cutoff) {
			kept = append(kept, at)
		}
	}
	if len(kept) >= voiceEnrollRateLimit {
		h.voiceAttempts[userID] = kept
		return false
	}
	h.voiceAttempts[userID] = append(kept, time.Now())
	return true
}
