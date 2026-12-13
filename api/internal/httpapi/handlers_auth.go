package httpapi

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson/primitive"

	"vocalflow/api/internal/auth"
	"vocalflow/api/internal/models"
	"vocalflow/api/internal/repo"
)

type signupRequest struct {
	Email           string `json:"email"`
	Password        string `json:"password"`
	Name            string `json:"name"`
	ConsentAccepted bool   `json:"consent_accepted"`
	ConsentVersion  string `json:"consent_version"`
}

func (h *Handlers) signup(w http.ResponseWriter, r *http.Request) {
	if ok, err := h.allowStrict(r.Context(), "rl:signup:"+h.clientIP(r), 30, time.Hour); err != nil {
		h.log.Error("signup rate limiter unavailable", "err", err)
		writeError(w, http.StatusServiceUnavailable, "AUTH_UNAVAILABLE", "Sign-up is temporarily unavailable. Try again.", nil)
		return
	} else if !ok {
		w.Header().Set("Retry-After", "3600")
		writeError(w, http.StatusTooManyRequests, "RATE_LIMITED", "Too many sign-up attempts. Try again later.", nil)
		return
	}

	var req signupRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	email := strings.ToLower(strings.TrimSpace(req.Email))
	if !emailRe.MatchString(email) || len(email) > 254 {
		h.fail(w, fieldErr("email", "Enter a valid email address."))
		return
	}
	if len([]rune(req.Password)) < 8 {
		h.fail(w, fieldErr("password", "Password must be at least 8 characters."))
		return
	}
	if len([]byte(req.Password)) > 128 {
		h.fail(w, fieldErr("password", "Password must be at most 128 bytes."))
		return
	}
	name := strings.TrimSpace(req.Name)
	if len([]rune(name)) < 2 || len([]rune(name)) > 80 {
		h.fail(w, fieldErr("name", "Enter your name."))
		return
	}
	if !req.ConsentAccepted || strings.TrimSpace(req.ConsentVersion) == "" {
		writeError(w, http.StatusUnprocessableEntity, "CONSENT_REQUIRED",
			"Please accept the terms and privacy notice to continue.", nil)
		return
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		h.log.Error("hash password", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not create the account.", nil)
		return
	}

	now := time.Now().UTC()
	user := &models.User{
		ID:                 primitive.NewObjectID(),
		Email:              email,
		PasswordHash:       hash,
		Name:               name,
		Role:               "owner",
		DPDPConsentAt:      now,
		DPDPConsentVersion: strings.TrimSpace(req.ConsentVersion),
		CreatedAt:          now,
	}

	if err := h.repo.CreateUser(r.Context(), user); err != nil {
		if errors.Is(err, repo.ErrEmailTaken) {
			writeError(w, http.StatusConflict, "EMAIL_TAKEN", "That email is already registered.", nil)
			return
		}
		h.log.Error("create user", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not create the account.", nil)
		return
	}

	token, err := h.tokens.Issue(user.ID.Hex())
	if err != nil {
		h.log.Error("issue token", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not start the session.", nil)
		return
	}
	h.setSessionCookie(w, r, token)

	payload, err := h.mePayload(r.Context(), user.ID)
	if err != nil {
		h.log.Error("me payload after signup", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Account created, but the session could not be loaded.", nil)
		return
	}
	writeJSON(w, http.StatusCreated, payload)
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (h *Handlers) login(w http.ResponseWriter, r *http.Request) {
	ip := h.clientIP(r)
	if ok, err := h.allowStrict(r.Context(), "rl:login-ip:"+ip, 30, 15*time.Minute); err != nil {
		h.log.Error("login IP rate limiter unavailable", "err", err)
		writeError(w, http.StatusServiceUnavailable, "AUTH_UNAVAILABLE", "Sign-in is temporarily unavailable. Try again.", nil)
		return
	} else if !ok {
		w.Header().Set("Retry-After", "900")
		writeError(w, http.StatusTooManyRequests, "RATE_LIMITED", "Too many attempts. Try again in a few minutes.", nil)
		return
	}

	var req loginRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	email := strings.ToLower(strings.TrimSpace(req.Email))
	if email == "" || req.Password == "" {
		writeError(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", "Email or password is incorrect.", nil)
		return
	}
	if len([]byte(req.Password)) > 128 {
		writeError(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", "Email or password is incorrect.", nil)
		return
	}

	emailKey := fmt.Sprintf("%x", sha256.Sum256([]byte(email)))
	if ok, err := h.allowStrict(r.Context(), "rl:login:"+ip+"|"+emailKey, 5, 15*time.Minute); err != nil {
		h.log.Error("login rate limiter unavailable", "err", err)
		writeError(w, http.StatusServiceUnavailable, "AUTH_UNAVAILABLE", "Sign-in is temporarily unavailable. Try again.", nil)
		return
	} else if !ok {
		w.Header().Set("Retry-After", "900")
		writeError(w, http.StatusTooManyRequests, "RATE_LIMITED", "Too many attempts. Try again in a few minutes.", nil)
		return
	}

	user, err := h.repo.UserByEmail(r.Context(), email)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			// Spend comparable time so an unknown email is not distinguishable.
			_, _ = auth.VerifyPassword(req.Password, h.dummyHash)
			writeError(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", "Email or password is incorrect.", nil)
			return
		}
		h.log.Error("find user", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not sign in.", nil)
		return
	}

	ok, err := auth.VerifyPassword(req.Password, user.PasswordHash)
	if err != nil || !ok {
		writeError(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", "Email or password is incorrect.", nil)
		return
	}

	if err := h.repo.TouchLogin(r.Context(), user.ID); err != nil {
		h.log.Warn("touch login", "err", err)
	}

	token, err := h.tokens.Issue(user.ID.Hex())
	if err != nil {
		h.log.Error("issue token", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not start the session.", nil)
		return
	}
	h.setSessionCookie(w, r, token)

	payload, err := h.mePayload(r.Context(), user.ID)
	if err != nil {
		h.log.Error("me payload after login", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Signed in, but the session could not be loaded.", nil)
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

func (h *Handlers) logout(w http.ResponseWriter, r *http.Request) {
	token := h.sessionToken(r)
	if token != "" {
		if claims, err := h.tokens.Parse(token); err == nil && claims.ExpiresAt != nil && time.Until(claims.ExpiresAt.Time) > 0 {
			userID, idErr := primitive.ObjectIDFromHex(claims.UserID)
			if idErr != nil {
				writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "Session expired. Sign in again.", nil)
				return
			}
			if err := h.repo.RevokeToken(r.Context(), claims.ID, userID, claims.ExpiresAt.Time); err != nil {
				h.log.Error("revoke session", "err", err)
				writeError(w, http.StatusServiceUnavailable, "AUTH_UNAVAILABLE", "Could not end the session. Try again.", nil)
				return
			}
		}
	}
	h.clearSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

// allow is a fixed-window limiter. Redis failure fails open: a shop owner must
// never be locked out because a cache container is down.
func (h *Handlers) allowStrict(ctx context.Context, key string, limit int64, window time.Duration) (bool, error) {
	n, err := h.rdb.Incr(ctx, key).Result()
	if err != nil {
		return false, err
	}
	if n == 1 {
		if err := h.rdb.Expire(ctx, key, window).Err(); err != nil {
			return false, err
		}
	}
	return n <= limit, nil
}

// allowSoft is a fixed-window limiter that fails open. Onboarding must keep
// working when Redis is degraded: the call is authenticated, the transcript is
// capped, and the model client has its own timeout.
func (h *Handlers) allowSoft(ctx context.Context, key string, limit int64, window time.Duration) bool {
	n, err := h.rdb.Incr(ctx, key).Result()
	if err != nil {
		h.log.Warn("rate limiter unavailable; allowing", "err", err)
		return true
	}
	if n == 1 {
		if err := h.rdb.Expire(ctx, key, window).Err(); err != nil {
			h.log.Warn("rate limiter expire", "err", err)
		}
	}
	return n <= limit
}
