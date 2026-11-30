package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"vocalflow/api/internal/ai"
	"vocalflow/api/internal/config"
	"vocalflow/api/internal/httpapi"
	"vocalflow/api/internal/migrate"
	"vocalflow/api/internal/store"
	"vocalflow/api/internal/stt"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}

	cfg := config.Load()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	if cfg.Env == "production" {
		if cfg.WeakSecret() {
			logger.Error("refusing to start: JWT_SECRET must be at least 32 bytes and must not be the development secret")
			os.Exit(1)
		}
		if !cfg.CookieSecure {
			logger.Error("refusing to start: COOKIE_SECURE must be true when APP_ENV=production")
			os.Exit(1)
		}
	}

	startedAt := time.Now()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	mongoClient, err := store.ConnectMongo(ctx, cfg.MongoURI)
	if err != nil {
		logger.Error("mongo unavailable", "err", err)
		os.Exit(1)
	}
	defer func() {
		_ = mongoClient.Disconnect(context.Background())
	}()

	db := mongoClient.Database(cfg.MongoDB)
	if err := migrate.Run(ctx, db); err != nil {
		logger.Error("migrations failed", "err", err)
		os.Exit(1)
	}

	rdb, err := store.ConnectRedis(ctx, cfg.RedisURL)
	if err != nil {
		logger.Error("redis unavailable", "err", err)
		os.Exit(1)
	}
	defer func() {
		_ = rdb.Close()
	}()

	transcriber, sttInfo := buildSTT(cfg, logger)
	defer transcriber.Close()

	llm := ai.NewLLM(cfg)

	modes := ai.Resolve(cfg)
	modes.STT = sttInfo
	modes.LLM = llm.Info()
	logger.Info("providers resolved",
		"stt", modes.STT.Name,
		"stt_available", modes.STT.Available,
		"stt_languages", modes.STT.Languages,
		"stt_model", modes.STT.Model,
		"tts", modes.TTS.Name,
		"llm", modes.LLM.Name,
		"llm_model", modes.LLM.Model,
		"llm_refine", cfg.LLMRefine && llm.Available(),
		"silent_mode", modes.SilentMode(),
	)

	logger.Info("startup complete", "ms", time.Since(startedAt).Milliseconds())

	handler := httpapi.New(cfg, db, rdb, modes, transcriber, llm, logger)
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", cfg.Addr, "version", cfg.Version)
		errCh <- srv.ListenAndServe()
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server stopped", "err", err)
			os.Exit(1)
		}
	case sig := <-stop:
		logger.Info("shutting down", "signal", sig.String())
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutdownCancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			logger.Error("graceful shutdown failed", "err", err)
		}
	}
}

// buildSTT applies the documented fallback chain and returns a provider that is
// honest about whether it can actually serve audio right now.
//
// Priority: Google > Deepgram > Sarvam > local Parakeet. The local model is
// loaded even when a remote provider is primary. A mistyped/revoked remote
// key then degrades down the chain instead of failing every turn.
func buildSTT(cfg config.Config, log *slog.Logger) (stt.Transcriber, ai.ProviderInfo) {
	type candidate struct {
		transcriber stt.Transcriber
		info        ai.ProviderInfo
		name        string
	}
	var chain []candidate
	want := func(name string) bool {
		return cfg.STTProvider == "auto" || cfg.STTProvider == name
	}

	if want(ai.STTGoogle) && cfg.GoogleSTTAPIKey != "" {
		g := stt.NewGoogle(cfg.GoogleSTTAPIKey, cfg.GoogleSTTModel)
		probeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		probeErr := g.Validate(probeCtx)
		cancel()
		switch {
		case probeErr == nil:
			log.Info("stt: google configured", "model", cfg.GoogleSTTModel)
			chain = append(chain, candidate{g, ai.ProviderInfo{
				Name: ai.STTGoogle, Available: true,
				Languages: []string{"en", "hi", "hinglish"}, DefaultLanguage: "en",
				Model: cfg.GoogleSTTModel,
			}, "google"})
		case errors.Is(probeErr, stt.ErrAuth):
			log.Error("stt: google key rejected; trying the next provider", "err", probeErr)
		default:
			log.Warn("stt: google validation failed; keeping it with fallbacks", "err", probeErr)
			chain = append(chain, candidate{g, ai.ProviderInfo{
				Name: ai.STTGoogle, Available: true,
				Languages: []string{"en", "hi", "hinglish"}, DefaultLanguage: "en",
				Model: cfg.GoogleSTTModel,
			}, "google"})
		}
	}

	if cfg.STTProvider != "local" && cfg.STTProvider != "moonshine" && cfg.STTProvider != "parakeet" {
		switch {
		case want(ai.STTDeepgram) && cfg.DeepgramAPIKey != "":
			dg := stt.NewDeepgram(cfg.DeepgramAPIKey, cfg.DeepgramModel)
			probeCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			probeErr := dg.Validate(probeCtx)
			cancel()
			switch {
			case probeErr == nil:
				log.Info("stt: deepgram configured", "model", cfg.DeepgramModel)
				chain = append(chain, candidate{dg, ai.ProviderInfo{
					Name: ai.STTDeepgram, Available: true,
					Languages: []string{"en", "hi", "hinglish"}, DefaultLanguage: "en",
					Model: cfg.DeepgramModel,
				}, "deepgram"})
			case errors.Is(probeErr, stt.ErrAuth):
				log.Error("stt: deepgram key rejected; trying the next provider", "err", probeErr)
			default:
				log.Warn("stt: deepgram validation failed; keeping it with fallbacks", "err", probeErr)
				chain = append(chain, candidate{dg, ai.ProviderInfo{
					Name: ai.STTDeepgram, Available: true,
					Languages: []string{"en", "hi", "hinglish"}, DefaultLanguage: "en",
					Model: cfg.DeepgramModel,
				}, "deepgram"})
			}
		case want(ai.STTSarvam) && cfg.SarvamAPIKey != "":
			log.Info("stt: sarvam configured")
			chain = append(chain, candidate{stt.NewSarvam(cfg.SarvamAPIKey), ai.ProviderInfo{
				Name: ai.STTSarvam, Available: true,
				Languages: []string{"en", "hi", "hinglish"}, DefaultLanguage: "en",
				Model: "saarika:v2",
			}, "sarvam"})
		}
	}

	if cfg.STTProvider == "local" || cfg.STTProvider == "moonshine" || cfg.STTProvider == "parakeet" || len(chain) == 0 || chain[len(chain)-1].name != "parakeet" {
		local, localErr := stt.NewParakeet(cfg.ModelDir, 2)
		if localErr == nil {
			local.Warmup()
			log.Info("stt: parakeet loaded", "dir", cfg.ModelDir)
			chain = append(chain, candidate{local, ai.ProviderInfo{
				Name: ai.STTLocal, Available: true,
				Languages: []string{"en"}, DefaultLanguage: "en",
				Model: "parakeet-tdt-0.6b-v2-int8",
			}, "parakeet"})
		} else {
			log.Warn("stt: parakeet unavailable", "err", localErr, "dir", cfg.ModelDir)
		}
	}

	if len(chain) == 0 {
		if cfg.SarvamAPIKey != "" {
			info := ai.ProviderInfo{
				Name: ai.STTSarvam, Available: true,
				Languages: []string{"en", "hi", "hinglish"}, DefaultLanguage: "en",
				Model: "saarika:v2",
			}
			return stt.NewSarvam(cfg.SarvamAPIKey), info
		}
		return stt.Disabled{Reason: "no local model and no remote STT key"},
			ai.ProviderInfo{Name: ai.STTLocal, Available: false, Reason: "model not loaded", Languages: []string{"en"}}
	}

	// Fold the chain right: each provider falls back to everything below it.
	var t stt.Transcriber = chain[len(chain)-1].transcriber
	for i := len(chain) - 2; i >= 0; i-- {
		t = &stt.Fallback{
			Primary:   chain[i].transcriber,
			Secondary: t,
			OnFallback: func(err error) {
				log.Warn("stt: provider failed; used next fallback", "err", err)
			},
		}
	}
	info := chain[0].info
	if len(chain) > 1 {
		names := make([]string, 0, len(chain)-1)
		for _, c := range chain[1:] {
			names = append(names, c.name)
		}
		info.Reason = "fallbacks ready: " + strings.Join(names, " > ")
	}
	return t, info
}

// healthcheck is a tiny subcommand used by the container healthcheck. It avoids
// depending on curl or wget inside the runtime image.
func healthcheck() int {
	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":8080"
	}

	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		host, port = "127.0.0.1", "8080"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}

	url := fmt.Sprintf("http://%s/healthz", net.JoinHostPort(host, port))
	client := &http.Client{Timeout: 2 * time.Second}
	res, err := client.Get(url)
	if err != nil {
		return 1
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
