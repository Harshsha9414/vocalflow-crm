package httpapi

import (
	"context"
	"net/http"
	"time"
)

func (h *Handlers) healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

// voiceStats is intentionally unauthenticated and PII-free: it exposes only
// process counters so a post-deploy check is one curl. The API is bound to
// loopback by default.
func (h *Handlers) voiceStats(w http.ResponseWriter, _ *http.Request) {
	stats := map[string]int64{
		"active_sessions": 0,
		"turns_completed": 0,
		"turns_barge_in":  0,
		"stt_reconnects":  0,
		"tts_errors":      0,
	}
	if h.gateway != nil {
		stats = h.gateway.Stats()
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, stats)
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
		"demo_mode":   !h.modes.STT.Available,
		"refine":      h.cfg.LLMRefine && h.llm != nil && h.llm.Available(),
		"voice_verification": map[string]any{
			"available": h.voiceAuth != nil,
		},
		"features": map[string]any{
			"ptt":           h.cfg.VoicePTT,
			"always_live":   h.cfg.VoiceAlwaysLive,
			"wake_word":     h.cfg.WakeWord,
			"llm_streaming": h.cfg.LLMStreaming,
		},
	})
}

func upDown(err error) string {
	if err != nil {
		return "down"
	}
	return "up"
}
