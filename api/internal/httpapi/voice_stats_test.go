package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestVoiceStatsWithoutGateway(t *testing.T) {
	h := &Handlers{}
	rec := httptest.NewRecorder()
	h.voiceStats(rec, httptest.NewRequest(http.MethodGet, "/v1/voice/stats", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var got map[string]int64
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body: %v", err)
	}
	for _, key := range []string{
		"active_sessions", "turns_completed", "turns_barge_in", "stt_reconnects", "tts_errors",
	} {
		if _, ok := got[key]; !ok {
			t.Fatalf("missing counter %q in %v", key, got)
		}
	}
}
