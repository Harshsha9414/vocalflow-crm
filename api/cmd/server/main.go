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
	"vocalflow/api/internal/brain"
	"vocalflow/api/internal/commit"
	"vocalflow/api/internal/config"
	"vocalflow/api/internal/httpapi"
	"vocalflow/api/internal/memory"
	"vocalflow/api/internal/migrate"
	"vocalflow/api/internal/repo"
	"vocalflow/api/internal/store"
	"vocalflow/api/internal/stt"
	"vocalflow/api/internal/tools"
	"vocalflow/api/internal/tts"
	"vocalflow/api/internal/voice"
)

// sarvamModelName keeps the reported model aligned with the requested one.
func sarvamModelName(model string) string {
	if strings.TrimSpace(model) != "" {
		return model
	}
	return stt.DefaultSarvamModel
}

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

	var opts []httpapi.Option
	{ // the streaming gateway is the only voice path
		if live, ok := transcriber.(stt.LiveTranscriber); ok {
			echoGate := cfg.VoiceEchoGate
			mgr := voice.NewManager(voice.NewRedisStore(rdb, 30*time.Minute))

			// Semantic memory: Mongo store, Gemini embeddings. If the embedder is
			// unconfigured the engine still works and simply retrieves nothing.
			memStore := memory.NewMongoStore(db)
			if err := memStore.EnsureIndexes(context.Background()); err != nil {
				logger.Warn("memory: index setup failed", "err", err)
			}

			var responder voice.Responder = voice.TemplateResponder{}
			if groq := brain.NewGroqChatFromEnv(); groq.Available() {
				rp := repo.New(db)
				gate := &brain.DecisionGate{Client: ai.NewDecisionsFromEnv()}

				memEngine := memory.NewEngine(memStore, ai.NewEmbeddingsFromEnv())

				candidate := &brain.Brain{
					Registry:  &tools.Registry{CRM: tools.NewRepoCRM(rp), Manager: mgr, Entity: gate},
					Chat:      groq,
					Gate:      gate,
					Committer: commit.New(rp, commit.Config{}),
					Manager:   mgr,
					Memory:    memEngine,
					Summaries: memStore,
					Router:    gate,
				}
				if err := candidate.Validate(); err != nil {
					logger.Warn("voice: brain not ready; using the template responder", "err", err)
				} else {
					responder = candidate
					logger.Info("voice: conversational brain enabled", "model", groq.Model)
				}
			}

			opts = append(opts, httpapi.WithGateway(&voice.Gateway{
				Manager:          mgr,
				STT:              live,
				TTS:              tts.NewClient(cfg.SarvamAPIKey, cfg.SarvamTTSModel),
				Reply:            responder,
				Log:              logger,
				EchoGate:         &echoGate,
				SessionSummaries: memStore,
				Metrics:          voice.NewMetrics(),
			}))
			logger.Info("voice: conversational gateway enabled", "echo_gate", echoGate)
		} else {
			logger.Error("voice: the transcriber cannot stream; the voice socket is unavailable")
		}
	}

	opts = append(opts, httpapi.WithDecisions(ai.NewDecisionsFromEnv()))
	handler := httpapi.New(cfg, db, rdb, modes, transcriber, llm, logger, opts...)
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

// buildSTT constructs the speech recogniser. Sarvam is the only provider, so
// there is no fallback chain left to fold: either the key is present and every
// turn is transcribed, or speech input is disabled with a clear reason.
func buildSTT(cfg config.Config, log *slog.Logger) (stt.Transcriber, ai.ProviderInfo) {
	info := ai.Resolve(cfg).STT
	if strings.TrimSpace(cfg.SarvamAPIKey) == "" {
		log.Warn("stt: SARVAM_API_KEY not set; voice input is disabled (typed turns still work)")
		return stt.Disabled{Reason: "SARVAM_API_KEY is not set"}, info
	}
	// The realtime recogniser is the only path. It embeds the batch client, so a
	// one-shot turn still has a fallback without a second provider.
	log.Info("stt: sarvam realtime configured", "model", info.Model, "mode", cfg.SarvamLiveMode)
	return stt.NewSarvamLive(cfg.SarvamAPIKey, cfg.SarvamModel, stt.SarvamLiveConfig{
		Mode:      cfg.SarvamLiveMode,
		SilenceMS: cfg.SarvamSilenceMS,
	}), info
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
