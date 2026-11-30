package httpapi

import (
	"context"
	"net/http"
	"time"

	"vocalflow/api/internal/ai"
)

func (h *Handlers) healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

func (h *Handlers) readyz(w http.ResponseWriter, r *http.Request) {
	mongoErr := func() error {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		return h.db.Client().Ping(ctx, nil)
	}()

	redisErr := func() error {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		return h.rdb.Ping(ctx).Err()
	}()

	status := http.StatusOK
	state := "ok"
	if mongoErr != nil || redisErr != nil {
		status = http.StatusServiceUnavailable
		state = "degraded"
	}

	writeJSON(w, status, map[string]any{
		"status":  state,
		"mongo":   upDown(mongoErr),
		"redis":   upDown(redisErr),
		"stt":     map[string]any{"name": h.modes.STT.Name, "available": h.modes.STT.Available},
		"llm":     map[string]any{"name": h.modes.LLM.Name, "available": h.modes.LLM.Available},
		"version": h.cfg.Version,
	})
}

func (h *Handlers) meta(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"version":     h.cfg.Version,
		"env":         h.cfg.Env,
		"modes":       h.modes,
		"silent_mode": h.modes.SilentMode(),
		"demo_mode":   h.modes.STT.Name == ai.STTLocal,
		"refine":      h.cfg.LLMRefine && h.llm != nil && h.llm.Available(),
	})
}

func upDown(err error) string {
	if err != nil {
		return "down"
	}
	return "up"
}
