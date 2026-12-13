package voice

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"vocalflow/api/internal/telemetry"
)

func TestLogTurnEmitsZeroPIIFields(t *testing.T) {
	var buf bytes.Buffer
	gw := &Gateway{Log: slog.New(slog.NewJSONHandler(&buf, nil)), Metrics: NewMetrics()}
	start := time.Now()
	s := &gwSession{g: gw, firstAudio: true, firstAudioAt: start.Add(80 * time.Millisecond)}

	ctx, _ := telemetry.NewTurn(context.Background())
	telemetry.RecordPrompt(ctx,
		"You are the assistant.\n\nOpen draft: customer Shyam secret\n\nContext: private fact",
		[]map[string]string{{"role": "user", "content": "Shyam said something private"}},
		[]string{"start_bill"},
	)
	telemetry.SetOutcome(ctx, telemetry.Clarify)
	telemetry.SetDecision(ctx, 17)
	telemetry.SetRoute(ctx, "zero_llm_read")
	telemetry.SetToolsSent(ctx, 2)
	s.logTurn(3, start, start.Add(-20*time.Millisecond), 5*time.Millisecond, ctx, telemetry.Clarify)

	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatalf("log is not JSON: %v\n%s", err, buf.String())
	}
	if rec["msg"] != "voice.turn" {
		t.Fatalf("msg = %v", rec["msg"])
	}
	for _, key := range []string{
		"turn_seq", "turn_outcome", "decision_route", "decision_ms", "tools_sent_count",
		"stt_to_brain_ms", "brain_ms", "first_audio_ms", "total_turn_ms", "prompt_bytes", "prefix_hash",
	} {
		if _, ok := rec[key]; !ok {
			t.Fatalf("missing log field %q: %s", key, buf.String())
		}
	}
	if rec["turn_outcome"] != "clarify" {
		t.Fatalf("turn_outcome = %v", rec["turn_outcome"])
	}
	if rec["decision_route"] != "zero_llm_read" || rec["decision_ms"].(float64) != 17 || rec["tools_sent_count"].(float64) != 2 {
		t.Fatalf("decision fields = %v %v %v", rec["decision_route"], rec["decision_ms"], rec["tools_sent_count"])
	}
	if rec["prefix_hash"] == "" || rec["prompt_bytes"].(float64) == 0 {
		t.Fatalf("prompt metrics missing: %s", buf.String())
	}
	if strings.Contains(buf.String(), "Shyam") || strings.Contains(buf.String(), "private") {
		t.Fatalf("log leaked transcript content: %s", buf.String())
	}
}

func TestStatsCounters(t *testing.T) {
	m := NewMetrics()
	m.AddActive(1)
	m.TurnCompleted()
	m.TurnCompleted()
	m.TurnBargeIn()
	m.STTReconnect()
	m.TTSError()
	gw := &Gateway{Metrics: m}

	got := gw.Stats()
	want := map[string]int64{
		"active_sessions": 1,
		"turns_completed": 2,
		"turns_barge_in":  1,
		"stt_reconnects":  1,
		"tts_errors":      1,
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("%s = %d, want %d", k, got[k], v)
		}
	}

	var nilGW *Gateway
	for k, v := range nilGW.Stats() {
		if v != 0 {
			t.Fatalf("nil gateway %s = %d, want 0", k, v)
		}
	}
}
