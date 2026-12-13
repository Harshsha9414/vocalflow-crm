package httpapi

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"

	"vocalflow/api/internal/ai"
	"vocalflow/api/internal/auth"
	"vocalflow/api/internal/config"
	"vocalflow/api/internal/onboarding"
	"vocalflow/api/internal/repo"
	"vocalflow/api/internal/stt"
	"vocalflow/api/internal/voice"
)

const (
	legacySessionCookie = "vocalflow_session"
	hostSessionCookie   = "__Host-vocalflow_session"
)

type ctxKey string

const userIDKey ctxKey = "uid"

type Handlers struct {
	cfg           config.Config
	db            *mongo.Database
	rdb           *redis.Client
	repo          *repo.Repo
	tokens        *auth.TokenIssuer
	modes         ai.Modes
	stt           stt.Transcriber
	llm           *ai.LLM
	log           *slog.Logger
	dummyHash     string
	gateway       *voice.Gateway
	decisions     *ai.Decisions
	onboardingSvc *onboarding.Service
	voiceAuth     voiceAuthClient

	voiceRateMu   sync.Mutex
	voiceAttempts map[string][]time.Time
}

// Option customises the handler set without changing the long-standing New
// signature for every existing caller.
type Option func(*Handlers)

// WithGateway swaps the voice socket onto the conversational gateway. When it is
// absent the deterministic turn machine serves /ws/voice unchanged.
func WithGateway(g *voice.Gateway) Option {
	return func(h *Handlers) { h.gateway = g }
}

// WithDecisions supplies the batched Decisions client used by document intake.
func WithDecisions(d *ai.Decisions) Option {
	return func(h *Handlers) { h.decisions = d }
}

// WithVoiceAuth supplies the speaker-verification client behind the voice
// lock settings endpoints. Absent means the control reports unavailable.
func WithVoiceAuth(c voiceAuthClient) Option {
	return func(h *Handlers) { h.voiceAuth = c }
}

func New(cfg config.Config, db *mongo.Database, rdb *redis.Client, modes ai.Modes, transcriber stt.Transcriber, llm *ai.LLM, log *slog.Logger, opts ...Option) http.Handler {
	// A valid hash used only to equalise timing when an email is unknown.
	dummyHash, _ := auth.HashPassword("timing-equalisation-only")

	h := &Handlers{
		cfg:           cfg,
		db:            db,
		rdb:           rdb,
		repo:          repo.New(db),
		tokens:        auth.NewTokenIssuer(cfg.JWTSecret, 7*24*time.Hour),
		modes:         modes,
		stt:           transcriber,
		llm:           llm,
		log:           log,
		dummyHash:     dummyHash,
		onboardingSvc: onboarding.NewService(llm),
	}
	for _, opt := range opts {
		opt(h)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", h.healthz)
	mux.HandleFunc("GET /readyz", h.readyz)
	mux.HandleFunc("GET /v1/meta", h.meta)
	mux.HandleFunc("GET /v1/voice/stats", h.voiceStats)

	mux.HandleFunc("POST /v1/auth/signup", h.signup)
	mux.HandleFunc("POST /v1/auth/login", h.login)
	mux.HandleFunc("POST /v1/auth/logout", h.logout)

	mux.Handle("GET /v1/me", h.requireAuth(http.HandlerFunc(h.me)))
	mux.Handle("PATCH /v1/me/business", h.requireAuth(http.HandlerFunc(h.saveBusiness)))
	mux.Handle("POST /v1/me/voice/enroll", h.requireAuth(http.HandlerFunc(h.enrollVoice)))
	mux.Handle("DELETE /v1/me/voice", h.requireAuth(http.HandlerFunc(h.disableVoice)))
	mux.Handle("POST /v1/onboarding/interpret", h.requireAuth(http.HandlerFunc(h.interpretOnboarding)))
	mux.Handle("POST /v1/onboarding/skip", h.requireAuth(http.HandlerFunc(h.skipOnboarding)))

	mux.Handle("GET /v1/customers", h.requireAuth(http.HandlerFunc(h.listCustomers)))
	mux.Handle("POST /v1/customers", h.requireAuth(http.HandlerFunc(h.createCustomer)))
	mux.Handle("GET /v1/customers/{id}", h.requireAuth(http.HandlerFunc(h.getCustomer)))
	mux.Handle("DELETE /v1/customers/{id}", h.requireAuth(http.HandlerFunc(h.deleteCustomer)))
	mux.Handle("GET /v1/customers/{id}/ledger", h.requireAuth(http.HandlerFunc(h.customerStatement)))
	mux.Handle("GET /v1/customers/{id}/notes", h.requireAuth(http.HandlerFunc(h.listNotes)))
	mux.Handle("POST /v1/customers/{id}/notes", h.requireAuth(http.HandlerFunc(h.createNote)))
	mux.Handle("DELETE /v1/customers/{id}/notes/{noteId}", h.requireAuth(http.HandlerFunc(h.deleteNote)))
	mux.Handle("GET /v1/items", h.requireAuth(http.HandlerFunc(h.listItems)))
	mux.Handle("GET /v1/items/{id}", h.requireAuth(http.HandlerFunc(h.getItem)))
	mux.Handle("DELETE /v1/items/{id}", h.requireAuth(http.HandlerFunc(h.deleteItem)))
	mux.Handle("GET /v1/analytics", h.requireAuth(http.HandlerFunc(h.analytics)))
	mux.Handle("GET /v1/payments", h.requireAuth(http.HandlerFunc(h.listPayments)))
	mux.Handle("POST /v1/payments/{id}/void", h.requireAuth(http.HandlerFunc(h.voidPayment)))
	mux.Handle("GET /v1/activity", h.requireAuth(http.HandlerFunc(h.activity)))
	mux.Handle("GET /v1/search", h.requireAuth(http.HandlerFunc(h.search)))

	mux.Handle("GET /v1/queries/sales", h.requireAuth(http.HandlerFunc(h.querySales)))
	mux.Handle("GET /v1/queries/stock", h.requireAuth(http.HandlerFunc(h.queryStock)))
	mux.Handle("GET /v1/queries/low-stock", h.requireAuth(http.HandlerFunc(h.queryLowStock)))

	mux.Handle("GET /v1/export/customers.csv", h.requireAuth(http.HandlerFunc(h.exportCustomers)))
	mux.Handle("GET /v1/export/items.csv", h.requireAuth(http.HandlerFunc(h.exportItems)))
	mux.Handle("GET /v1/export/invoices.csv", h.requireAuth(http.HandlerFunc(h.exportInvoices)))

	mux.Handle("POST /v1/demo/seed", h.requireAuth(http.HandlerFunc(h.seedDemo)))
	mux.Handle("DELETE /v1/demo", h.requireAuth(http.HandlerFunc(h.purgeDemo)))

	mux.Handle("GET /v1/invoices", h.requireAuth(http.HandlerFunc(h.listInvoices)))
	mux.Handle("GET /v1/invoices/{id}", h.requireAuth(http.HandlerFunc(h.getInvoice)))
	mux.Handle("GET /v1/invoices/{id}/qr.png", h.requireAuth(http.HandlerFunc(h.invoiceQR)))
	mux.Handle("POST /v1/invoices/{id}/void", h.requireAuth(http.HandlerFunc(h.voidInvoice)))

	mux.Handle("POST /v1/documents/triage", h.requireAuth(http.HandlerFunc(h.triageDocument)))
	mux.Handle("GET /ws/voice", h.requireAuth(http.HandlerFunc(h.gatewayWS)))

	return h.recoverer(h.requestID(h.securityHeaders(h.cors(h.accessLog(mux)))))
}

// --- middleware ----------------------------------------------------------

func (h *Handlers) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				h.log.Error("panic", "err", rec, "path", r.URL.Path, "request_id", requestIDFrom(r.Context()))
				writeError(w, http.StatusInternalServerError, "INTERNAL", "Something went wrong. Your data is safe.", nil)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (h *Handlers) requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-Id")
		if id == "" {
			var b [8]byte
			_, _ = rand.Read(b[:])
			id = hex.EncodeToString(b[:])
		}
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, r.WithContext(contextWithRequestID(r.Context(), id)))
	})
}

func (h *Handlers) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		if h.cfg.CookieSecure || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		if strings.HasPrefix(r.URL.Path, "/v1/") || r.URL.Path == "/ws/voice" {
			w.Header().Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func (h *Handlers) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		allowed := origin != "" && h.originAllowed(origin)
		w.Header().Add("Vary", "Origin")

		if allowed {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Idempotency-Key, X-Request-Id")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Max-Age", "600")
			w.Header().Add("Vary", "Origin")
		}

		if r.Method == http.MethodOptions {
			if !allowed {
				writeError(w, http.StatusForbidden, "ORIGIN_NOT_ALLOWED", "This origin is not allowed.", nil)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}

		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if origin != "" && !allowed {
				writeError(w, http.StatusForbidden, "ORIGIN_NOT_ALLOWED", "This origin is not allowed.", nil)
				return
			}
			if strings.EqualFold(r.Header.Get("Sec-Fetch-Site"), "cross-site") {
				writeError(w, http.StatusForbidden, "CSRF_BLOCKED", "Cross-site state changes are blocked.", nil)
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

func (h *Handlers) originAllowed(origin string) bool {
	for _, o := range h.cfg.AllowedOrigins {
		if strings.EqualFold(o, origin) {
			return true
		}
	}
	return false
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController (used by the WebSocket upgrader) reach the
// real writer. Without these delegations, wrapping the writer with a status
// recorder silently breaks WebSocket upgrades with a 501.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, fmt.Errorf("httpapi: underlying writer does not support hijacking")
	}
	return h.Hijack()
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (h *Handlers) accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)

		status := sw.status
		if status == 0 {
			status = http.StatusOK
		}
		h.log.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", status,
			"ms", time.Since(start).Milliseconds(),
			"request_id", requestIDFrom(r.Context()),
		)
	})
}

func (h *Handlers) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := h.sessionToken(r)
		if token == "" {
			writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "Sign in to continue.", nil)
			return
		}
		claims, err := h.tokens.Parse(token)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "Session expired. Sign in again.", nil)
			return
		}
		revoked, err := h.repo.TokenRevoked(r.Context(), claims.ID)
		if err != nil {
			h.log.Error("session revocation check", "err", err)
			writeError(w, http.StatusServiceUnavailable, "AUTH_UNAVAILABLE", "Sign-in is temporarily unavailable. Try again.", nil)
			return
		}
		if revoked {
			h.clearSessionCookie(w)
			writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "Session ended. Sign in again.", nil)
			return
		}
		ctx := contextWithUserID(r.Context(), claims.UserID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// --- helpers -------------------------------------------------------------

type requestIDKey ctxKey

const reqIDKey requestIDKey = "rid"

func contextWithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, reqIDKey, id)
}

func requestIDFrom(ctx context.Context) string {
	v, _ := ctx.Value(reqIDKey).(string)
	return v
}

func contextWithUserID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, userIDKey, id)
}

func userIDFrom(ctx context.Context) (primitive.ObjectID, bool) {
	v, ok := ctx.Value(userIDKey).(string)
	if !ok || v == "" {
		return primitive.NilObjectID, false
	}
	id, err := primitive.ObjectIDFromHex(v)
	if err != nil {
		return primitive.NilObjectID, false
	}
	return id, true
}

func (h *Handlers) cookieName() string {
	if h.cfg.CookieSecure {
		return hostSessionCookie
	}
	return legacySessionCookie
}

func (h *Handlers) sessionToken(r *http.Request) string {
	names := []string{h.cookieName()}
	if h.cfg.CookieSecure {
		names = append(names, legacySessionCookie)
	}
	for _, name := range names {
		if c, err := r.Cookie(name); err == nil && c.Value != "" {
			return c.Value
		}
	}
	return ""
}

func requestIsSecure(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func isLoopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func (h *Handlers) setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	maxAge := 7 * 24 * 60 * 60
	secure := h.cfg.CookieSecure
	http.SetCookie(w, &http.Cookie{
		Name:     h.cookieName(),
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		MaxAge:   maxAge,
		Expires:  time.Now().Add(time.Duration(maxAge) * time.Second),
	})
	if h.cookieName() != legacySessionCookie {
		// Some browsers refuse Secure/__Host- cookies on plain HTTP even for
		// localhost. Keep a non-Secure loopback fallback so local signup/login
		// cannot bounce the user to /login after a successful API response.
		// Production HTTPS never receives this fallback.
		if !requestIsSecure(r) && isLoopbackHost(r.Host) {
			http.SetCookie(w, &http.Cookie{
				Name:     legacySessionCookie,
				Value:    token,
				Path:     "/",
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
				Secure:   false,
				MaxAge:   maxAge,
				Expires:  time.Now().Add(time.Duration(maxAge) * time.Second),
			})
		} else {
			http.SetCookie(w, &http.Cookie{Name: legacySessionCookie, Value: "", Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: false, MaxAge: -1})
		}
	}
}

func (h *Handlers) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: hostSessionCookie, Value: "", Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: true, MaxAge: -1})
	http.SetCookie(w, &http.Cookie{Name: legacySessionCookie, Value: "", Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: false, MaxAge: -1})
}

func (h *Handlers) clientIP(r *http.Request) string {
	if h.cfg.TrustProxyHeaders {
		if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
			first := strings.TrimSpace(strings.Split(forwarded, ",")[0])
			if net.ParseIP(first) != nil {
				return first
			}
		}
		if real := strings.TrimSpace(r.Header.Get("X-Real-IP")); net.ParseIP(real) != nil {
			return real
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

type apiErr struct {
	status  int
	code    string
	message string
	details any
}

func fieldErr(field, message string) *apiErr {
	return &apiErr{
		status:  http.StatusUnprocessableEntity,
		code:    "VALIDATION_FAILED",
		message: message,
		details: map[string]any{"field": field},
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v == nil {
		return
	}
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string, details any) {
	body := map[string]any{
		"error": map[string]any{
			"code":    code,
			"message": message,
		},
	}
	if details != nil {
		body["error"].(map[string]any)["details"] = details
	}
	writeJSON(w, status, body)
}

func (h *Handlers) fail(w http.ResponseWriter, e *apiErr) {
	writeError(w, e.status, e.code, e.message, e.details)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	contentType := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if !strings.HasPrefix(contentType, "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "Send application/json.", nil)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "Request body is too large.", nil)
			return false
		}
		writeError(w, http.StatusBadRequest, "BAD_REQUEST", "Malformed request body.", nil)
		return false
	}
	return true
}
