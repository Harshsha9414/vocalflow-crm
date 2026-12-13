package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson/primitive"

	"vocalflow/api/internal/models"
	"vocalflow/api/internal/onboarding"
	"vocalflow/api/internal/repo"
)

type interpretRequest struct {
	Step       string `json:"step"`
	Transcript string `json:"transcript"`
	Language   string `json:"language"`
}

type interpretResponse struct {
	Value      string  `json:"value"`
	Valid      bool    `json:"valid"`
	Confidence float64 `json:"confidence"`
	Source     string  `json:"source"`
	Reason     string  `json:"reason,omitempty"`
}

type skipRequest struct {
	Step string `json:"step"`
}

// interpretOnboarding turns one transcript into one proposed answer. It never
// writes: the client shows the value on a verification card and saves it with
// the normal PATCH /v1/me/business only after Confirm.
func (h *Handlers) interpretOnboarding(w http.ResponseWriter, r *http.Request) {
	uid, ok := userIDFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "Sign in to continue.", nil)
		return
	}

	// Fail open: a degraded Redis must not block account setup. The endpoint is
	// authenticated and the transcript is capped, so the worst case is a bounded
	// number of model calls per user.
	if !h.allowSoft(r.Context(), "rl:onboard:"+uid.Hex(), 60, time.Hour) {
		w.Header().Set("Retry-After", "3600")
		writeError(w, http.StatusTooManyRequests, "RATE_LIMITED", "Too many attempts. Try again later.", nil)
		return
	}

	var req interpretRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	step := onboarding.Step(strings.TrimSpace(req.Step))
	if !onboarding.IsStep(string(step)) {
		h.fail(w, fieldErr("step", "Unknown onboarding step."))
		return
	}
	transcript := strings.TrimSpace(req.Transcript)
	if transcript == "" {
		h.fail(w, fieldErr("transcript", "Say or type an answer first."))
		return
	}
	if len([]rune(transcript)) > 1000 {
		h.fail(w, fieldErr("transcript", "That answer is too long."))
		return
	}
	language := strings.TrimSpace(req.Language)
	if language == "" {
		language = "en"
	}
	if !onboarding.IsLanguage(language) {
		h.fail(w, fieldErr("language", "Language must be en, hi or hinglish."))
		return
	}

	_, current, apiE := h.onboardingState(r.Context(), uid)
	if apiE != nil {
		h.fail(w, apiE)
		return
	}
	if current == onboarding.StepDone {
		writeError(w, http.StatusConflict, "ONBOARDING_COMPLETE", "Onboarding is already complete.", nil)
		return
	}
	if step != current {
		writeError(w, http.StatusConflict, "STEP_MISMATCH", "Onboarding has moved to another step.",
			map[string]any{"current_step": string(current)})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()

	answer := h.onboardingSvc.Interpret(ctx, step, transcript, language)
	writeJSON(w, http.StatusOK, interpretResponse{
		Value:      answer.Value,
		Valid:      answer.Valid,
		Confidence: answer.Confidence,
		Source:     string(answer.Source),
		Reason:     answer.Reason,
	})
}

// skipOnboarding applies the server-owned default for one step and returns the
// updated account. Defaults run through applyBusinessPatch, so skipping cannot
// bypass the same validation as a typed answer.
func (h *Handlers) skipOnboarding(w http.ResponseWriter, r *http.Request) {
	uid, ok := userIDFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "Sign in to continue.", nil)
		return
	}

	var req skipRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	step := onboarding.Step(strings.TrimSpace(req.Step))
	if !onboarding.IsStep(string(step)) {
		h.fail(w, fieldErr("step", "Unknown onboarding step."))
		return
	}

	user, current, apiE := h.onboardingState(r.Context(), uid)
	if apiE != nil {
		h.fail(w, apiE)
		return
	}
	if current == onboarding.StepDone {
		writeError(w, http.StatusConflict, "ONBOARDING_COMPLETE", "Onboarding is already complete.", nil)
		return
	}
	if step != current {
		writeError(w, http.StatusConflict, "STEP_MISMATCH", "Onboarding has moved to another step.",
			map[string]any{"current_step": string(current)})
		return
	}

	patch := onboarding.DefaultPatch(step, user.Name)
	if patch == nil {
		h.fail(w, fieldErr("step", "This step cannot be skipped."))
		return
	}

	payload, apiE := h.applyBusinessPatch(r.Context(), uid, patch)
	if apiE != nil {
		h.fail(w, apiE)
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

// onboardingState loads the authenticated user's business and returns the step
// the server believes is current. Interpret/skip both refuse a stale step so a
// second tab cannot write the wrong field.
func (h *Handlers) onboardingState(ctx context.Context, uid primitive.ObjectID) (*models.User, onboarding.Step, *apiErr) {
	user, err := h.repo.UserByID(ctx, uid)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			return nil, "", &apiErr{status: http.StatusUnauthorized, code: "AUTH_REQUIRED", message: "Session is no longer valid."}
		}
		h.log.Error("load user", "err", err)
		return nil, "", &apiErr{status: http.StatusInternalServerError, code: "INTERNAL", message: "Could not load your account."}
	}

	var business *models.Business
	if user.BusinessID != nil {
		business, err = h.repo.BusinessByID(ctx, *user.BusinessID)
		if errors.Is(err, repo.ErrNotFound) {
			business = nil
		} else if err != nil {
			h.log.Error("load business", "err", err)
			return nil, "", &apiErr{status: http.StatusInternalServerError, code: "INTERNAL", message: "Could not load your account."}
		}
	}
	return user, onboarding.Next(business), nil
}
