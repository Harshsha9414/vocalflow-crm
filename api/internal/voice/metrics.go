package voice

import "sync/atomic"

// Metrics holds the runtime counters exposed by GET /v1/voice/stats. They are
// intentionally process-local and PII-free: after a deploy, one curl answers
// "is the voice path alive and are turns completing?".
type Metrics struct {
	activeSessions     atomic.Int64
	turnsCompleted     atomic.Int64
	turnsBargeIn       atomic.Int64
	sttReconnects      atomic.Int64
	ttsErrors          atomic.Int64
	speakerVerified    atomic.Int64
	speakerRejected    atomic.Int64
	speakerUnavailable atomic.Int64
}

func NewMetrics() *Metrics { return &Metrics{} }

func (m *Metrics) AddActive(delta int64) {
	if m == nil {
		return
	}
	m.activeSessions.Add(delta)
}

func (m *Metrics) TurnCompleted() {
	if m == nil {
		return
	}
	m.turnsCompleted.Add(1)
}

func (m *Metrics) TurnBargeIn() {
	if m == nil {
		return
	}
	m.turnsBargeIn.Add(1)
}

func (m *Metrics) STTReconnect() {
	if m == nil {
		return
	}
	m.sttReconnects.Add(1)
}

func (m *Metrics) TTSError() {
	if m == nil {
		return
	}
	m.ttsErrors.Add(1)
}

func (m *Metrics) SpeakerVerified() {
	if m == nil {
		return
	}
	m.speakerVerified.Add(1)
}

func (m *Metrics) SpeakerRejected() {
	if m == nil {
		return
	}
	m.speakerRejected.Add(1)
}

func (m *Metrics) SpeakerUnavailable() {
	if m == nil {
		return
	}
	m.speakerUnavailable.Add(1)
}

// Snapshot is the JSON body served by /v1/voice/stats.
func (m *Metrics) Snapshot() map[string]int64 {
	out := map[string]int64{
		"active_sessions":     0,
		"turns_completed":     0,
		"turns_barge_in":      0,
		"stt_reconnects":      0,
		"tts_errors":          0,
		"speaker_verified":    0,
		"speaker_rejected":    0,
		"speaker_unavailable": 0,
	}
	if m == nil {
		return out
	}
	out["active_sessions"] = m.activeSessions.Load()
	out["turns_completed"] = m.turnsCompleted.Load()
	out["turns_barge_in"] = m.turnsBargeIn.Load()
	out["stt_reconnects"] = m.sttReconnects.Load()
	out["tts_errors"] = m.ttsErrors.Load()
	out["speaker_verified"] = m.speakerVerified.Load()
	out["speaker_rejected"] = m.speakerRejected.Load()
	out["speaker_unavailable"] = m.speakerUnavailable.Load()
	return out
}
