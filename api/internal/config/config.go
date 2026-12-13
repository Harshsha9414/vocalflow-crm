package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Config is the whole runtime configuration. Every field has a working default so
// the stack boots with no .env file at all (decision: zero-config).
type Config struct {
	Addr    string
	Env     string
	Version string

	JWTSecret         string
	CookieSecure      bool
	TrustProxyHeaders bool
	AllowedOrigins    []string

	MongoURI string
	MongoDB  string
	RedisURL string

	TTSProvider string
	LLMProvider string

	// Conversation features. They default off; Phase 0 ships the measurement
	// and the flags, Phase 1 ships the behaviour.
	VoicePTT        bool
	VoiceAlwaysLive bool
	WakeWord        bool
	LLMStreaming    bool

	SarvamAPIKey string
	SarvamModel  string
	// SarvamStreaming switches the recogniser from the batch endpoint to the
	// realtime socket. Off until the conversational gateway replaces the
	// deterministic turn machine: the old parser reads mixed-script codemix
	// output less reliably than batch Devanagari.
	SarvamLiveMode  string
	SarvamSilenceMS int
	SarvamTTSModel  string
	VoiceEchoGate   bool
	LLMAPIKey       string
	LLMBaseURL      string
	LLMModel        string
	LLMRefine       bool
	LLMRefineModel  string
	LocalLLMURL     string

	// DecisionAPIKey is dedicated to the Gemini Decisions API precision gate and
	// nothing else. It is deliberately not used for chat, embeddings or speech:
	// a compromised or misconfigured key must not be able to reach the model that
	// confirms money writes, and this key must not be reusable elsewhere.
	DecisionAPIKey string
	DecisionAPIURL string
	DecisionModel  string

	// Speaker verification (voice lock). Optional: with no API key the feature
	// is disabled entirely and voice turns behave as before.
	VoiceAuthURL              string
	VoiceAuthAPIKey           string
	VoiceAuthThreshold        float64 // 0 means "let the service use its default"
	VoiceAuthThresholdInvalid bool
	VoiceAuthTimeoutMS        int
	VoiceAuthTrustSeconds     int
}

func Load() Config {
	production := env("APP_ENV", "development") == "production"

	threshold, thresholdInvalid := envThreshold("VOICE_AUTH_THRESHOLD")

	return Config{
		Addr:    env("ADDR", ":8080"),
		Env:     env("APP_ENV", "development"),
		Version: env("APP_VERSION", "1.0.0-rc2"),

		JWTSecret:         env("JWT_SECRET", "dev-only-insecure-secret-change-me"),
		CookieSecure:      envBool("COOKIE_SECURE", production),
		TrustProxyHeaders: envBool("TRUST_PROXY_HEADERS", false),
		AllowedOrigins:    splitCSV(env("ALLOWED_ORIGINS", "http://localhost:3000,http://127.0.0.1:3000")),

		MongoURI: env("MONGO_URI", "mongodb://mongo:27017/vocalflow?replicaSet=rs0"),
		MongoDB:  env("MONGO_DB", "vocalflow"),
		RedisURL: env("REDIS_URL", "redis://redis:6379"),

		TTSProvider: strings.ToLower(env("TTS_PROVIDER", "auto")),
		LLMProvider: strings.ToLower(env("LLM_PROVIDER", "auto")),

		VoicePTT:        envBool("VOICE_PTT", false),
		VoiceAlwaysLive: envBool("VOICE_ALWAYS_LIVE", false),
		WakeWord:        envBool("WAKE_WORD", false),
		LLMStreaming:    envBool("LLM_STREAMING", false),

		SarvamAPIKey:    env("SARVAM_API_KEY", ""),
		SarvamModel:     env("SARVAM_MODEL", "saaras:v4"),
		SarvamLiveMode:  env("SARVAM_LIVE_MODE", "codemix"),
		SarvamSilenceMS: envInt("SARVAM_SILENCE_MS", 500),
		SarvamTTSModel:  env("SARVAM_TTS_MODEL", "bulbul:v4-flash"),
		VoiceEchoGate:   envBool("VOICE_ECHO_GATE", true),
		LLMAPIKey:       envFirst("GROQ_API_KEY", "LLM_API_KEY"),
		LLMBaseURL:      env("LLM_BASE_URL", "https://api.groq.com/openai/v1"),
		LLMModel:        env("LLM_MODEL", "qwen/qwen3.8-27b"),
		LLMRefine:       envBool("LLM_REFINE", true),
		LLMRefineModel:  env("LLM_REFINE_MODEL", "qwen/qwen3.8-27b"),
		LocalLLMURL:     env("LOCAL_LLM_URL", "http://llm:8080/v1"),

		DecisionAPIKey: env("DECISION_API_KEY", ""),
		DecisionAPIURL: env("DECISION_API_URL", ""),
		DecisionModel:  env("DECISION_MODEL", "gemini-decision-1"),

		VoiceAuthURL:              strings.TrimRight(env("VOICE_AUTH_URL", "http://localhost:8000"), "/"),
		VoiceAuthAPIKey:           env("VOICE_AUTH_API_KEY", ""),
		VoiceAuthThreshold:        threshold,
		VoiceAuthThresholdInvalid: thresholdInvalid,
		VoiceAuthTimeoutMS:        envInt("VOICE_AUTH_TIMEOUT_MS", 6000),
		VoiceAuthTrustSeconds:     envInt("VOICE_AUTH_TRUST_SECONDS", 300),
	}
}

// InsecureSecret reports whether the build is running on the public dev secret.
// Production refuses to start with it (see main).
func (c Config) InsecureSecret() bool {
	return c.JWTSecret == "dev-only-insecure-secret-change-me"
}

// WeakSecret rejects the public development secret and short signing keys.
// HMAC-SHA256 keys shorter than 32 bytes are not acceptable for production.
func (c Config) WeakSecret() bool {
	return c.InsecureSecret() || len([]byte(c.JWTSecret)) < 32
}

func env(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return v
	}
	return fallback
}

// envFirst lets both the provider-specific name (GROQ_API_KEY) and the generic
// name (LLM_API_KEY) work. The first non-empty value wins.
func envFirst(keys ...string) string {
	for _, k := range keys {
		if v, ok := os.LookupEnv(k); ok && strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func envInt(key string, fallback int) int {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return fallback
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return fallback
	}
	return n
}

// envThreshold parses the optional cosine-similarity threshold. Empty means
// "unset" (the service default applies). A value outside (0, 1] is reported
// invalid so startup can warn and the service default is used instead.
func envThreshold(key string) (float64, bool) {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || f <= 0 || f > 1 {
		return 0, true
	}
	return f, false
}

func envBool(key string, fallback bool) bool {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return fallback
	}
	b, err := strconv.ParseBool(strings.TrimSpace(v))
	if err != nil {
		return fallback
	}
	return b
}

func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Validate refuses to start the API without what the voice pipeline needs.
// needs to serve a turn.
func (c Config) Validate() error {
	var missing []string
	if strings.TrimSpace(c.SarvamAPIKey) == "" {
		missing = append(missing, "SARVAM_API_KEY")
	}
	if strings.TrimSpace(c.LLMAPIKey) == "" {
		missing = append(missing, "GROQ_API_KEY (or LLM_API_KEY)")
	}
	if strings.TrimSpace(c.SarvamTTSModel) == "" {
		missing = append(missing, "SARVAM_TTS_MODEL")
	}
	if len(missing) > 0 {
		return fmt.Errorf("conversational voice is enabled but missing: %s", strings.Join(missing, ", "))
	}
	return nil
}

// Warnings reports settings that will work but are known to be wrong for
// this account, so the operator sees them at boot rather than in a failed turn.
func (c Config) Warnings() []string {
	var out []string
	model := strings.ToLower(c.LLMModel)
	if strings.Contains(model, "llama-3.3") {
		out = append(out, "LLM_MODEL llama-3.3 is not available on this Groq tier and rejects tool calls; use openai/gpt-oss-120b")
	}
	if !c.VoiceEchoGate && strings.TrimSpace(c.SarvamAPIKey) == "" {
		out = append(out, "VOICE_ECHO_GATE=false relies on server VAD, which needs the streaming recogniser")
	}
	if c.VoiceAuthThresholdInvalid {
		out = append(out, "VOICE_AUTH_THRESHOLD is not a number between 0 and 1; ignoring it and using the verification service default")
	}
	return out
}
