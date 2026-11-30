package config

import (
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

	STTProvider string
	TTSProvider string
	LLMProvider string

	GoogleSTTAPIKey string
	GoogleSTTModel  string

	DeepgramAPIKey string
	DeepgramModel  string

	SarvamAPIKey   string
	LLMAPIKey      string
	LLMBaseURL     string
	LLMModel       string
	LLMRefine      bool
	LLMRefineModel string
	LocalLLMURL    string

	ModelDir string
}

func Load() Config {
	production := env("APP_ENV", "development") == "production"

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

		STTProvider: strings.ToLower(env("STT_PROVIDER", "auto")),
		TTSProvider: strings.ToLower(env("TTS_PROVIDER", "auto")),
		LLMProvider: strings.ToLower(env("LLM_PROVIDER", "auto")),

		GoogleSTTAPIKey: envFirst("GOOGLE_STT_API_KEY", "GOOGLE_API_KEY"),
		GoogleSTTModel:  env("GOOGLE_STT_MODEL", "gemini-3.5-transcribe-live"),

		DeepgramAPIKey: env("DEEPGRAM_API_KEY", ""),
		DeepgramModel:  env("DEEPGRAM_MODEL", "nova-3"),

		SarvamAPIKey:   env("SARVAM_API_KEY", ""),
		LLMAPIKey:      envFirst("GROQ_API_KEY", "LLM_API_KEY"),
		LLMBaseURL:     env("LLM_BASE_URL", "https://api.groq.com/openai/v1"),
		LLMModel:       env("LLM_MODEL", "qwen/qwen3.8-27b"),
		LLMRefine:      envBool("LLM_REFINE", true),
		LLMRefineModel: env("LLM_REFINE_MODEL", "qwen/qwen3.8-27b"),
		LocalLLMURL:    env("LOCAL_LLM_URL", "http://llm:8080/v1"),

		ModelDir: env("MODEL_DIR", "/models"),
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
