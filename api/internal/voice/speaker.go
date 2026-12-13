package voice

import (
	"context"
	"time"

	"vocalflow/api/internal/stt"
)

// Speaker verification (the per-user voice lock) lives here. The gateway
// buffers the exact PCM frames the recogniser heard, verifies them before
// the brain runs, and fails closed on every doubt: mismatch, malformed
// result, timeout or a dead service all block the turn.

const (
	// DefaultTrustWindow is how long a short utterance may ride on a recent
	// successful verification. Refreshed by every success, cleared by any
	// failure.
	DefaultTrustWindow = 5 * time.Minute

	speakerVerifyTimeout     = 6 * time.Second
	maxSpeakerBufferBytes    = 320000 // 10s of 16 kHz mono PCM16
	speakerReasonOK          = "ok"
	speakerReasonMismatch    = "mismatch"
	speakerReasonTooShort    = "too_short"
	speakerReasonNotEnrolled = "not_enrolled"
	speakerReasonInvalid     = "invalid_audio"
	speakerReasonUnavailable = "unavailable"
)

// SpeakerCheck is one verification outcome, already mapped off the wire
// protocol so the gateway never imports the HTTP client.
type SpeakerCheck struct {
	Allowed   bool
	Reason    string // ok | mismatch | too_short | not_enrolled | invalid_audio | unavailable
	Score     float64
	Threshold float64
}

// SpeakerVerifier checks one utterance against the enrolled voiceprint of
// userID. A nil verifier on the gateway means the lock is not configured.
type SpeakerVerifier interface {
	Verify(ctx context.Context, userID string, pcm []byte) (SpeakerCheck, error)
}

// speakerPending is an early verification started at utterance_end. length
// is the buffer size it covered; dispatch reuses it only when the buffer
// has not grown since.
type speakerPending struct {
	done   chan struct{}
	length int
	check  SpeakerCheck
	err    error
}

func (g *Gateway) trustWindow() time.Duration {
	if g.TrustWindow > 0 {
		return g.TrustWindow
	}
	return DefaultTrustWindow
}

func (s *gwSession) isDictation() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dictation
}

func (s *gwSession) speakerRequired() bool {
	return s.info.RequireSpeakerVerification && !s.info.Dictation && !s.isDictation()
}

// appendSpeakerAudio buffers the frames of the current utterance. Only
// dispatch consumes the buffer; no client control message clears it.
func (s *gwSession) appendSpeakerAudio(data []byte) {
	if !s.speakerRequired() {
		return
	}
	s.audioMu.Lock()
	defer s.audioMu.Unlock()
	room := maxSpeakerBufferBytes - len(s.audioBuf)
	if room <= 0 {
		return
	}
	if len(data) > room {
		data = data[:room]
	}
	s.audioBuf = append(s.audioBuf, data...)
}

// startEarlySpeakerCheck verifies the utterance buffered so far in the
// background, overlapping the final-gap wait before dispatch. The buffer is
// deliberately not cleared: dispatch re-checks if more audio arrived.
func (s *gwSession) startEarlySpeakerCheck() {
	if !s.speakerRequired() || s.g.Verifier == nil {
		return
	}
	s.audioMu.Lock()
	if len(s.audioBuf) == 0 {
		s.audioMu.Unlock()
		return
	}
	snapshot := append([]byte(nil), s.audioBuf...)
	pending := &speakerPending{done: make(chan struct{}), length: len(snapshot)}
	s.pendingCheck = pending
	s.audioMu.Unlock()

	go func() {
		ctx := s.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		vctx, cancel := context.WithTimeout(ctx, speakerVerifyTimeout)
		check, err := s.g.Verifier.Verify(vctx, s.info.UserID, snapshot)
		cancel()
		pending.check = check
		pending.err = err
		close(pending.done)
	}()
}

// takeSpeakerAudio hands the buffered utterance (and any in-flight early
// check covering it) to dispatch, and resets both for the next utterance.
func (s *gwSession) takeSpeakerAudio() ([]byte, *speakerPending) {
	s.audioMu.Lock()
	defer s.audioMu.Unlock()
	audio := s.audioBuf
	pending := s.pendingCheck
	s.audioBuf = nil
	s.pendingCheck = nil
	return audio, pending
}

func (s *gwSession) setSpeakerTrust() {
	s.audioMu.Lock()
	defer s.audioMu.Unlock()
	s.verifiedUntil = time.Now().Add(s.g.trustWindow())
}

func (s *gwSession) clearSpeakerTrust() {
	s.audioMu.Lock()
	defer s.audioMu.Unlock()
	s.verifiedUntil = time.Time{}
}

func (s *gwSession) withinSpeakerTrust() bool {
	s.audioMu.Lock()
	defer s.audioMu.Unlock()
	return !s.verifiedUntil.IsZero() && time.Now().Before(s.verifiedUntil)
}

// speakerBlock is a refused turn: the wire code, both spoken texts and
// whether the client may retry.
type speakerBlock struct {
	code      string
	reason    string
	msgEn     string
	msgHi     string
	retryable bool
}

func (b *speakerBlock) spoken(language string) string {
	if stt.NormalizeLanguage(language) == stt.LanguageEnglish {
		return b.msgEn
	}
	return b.msgHi
}

func speakerBlocks() map[string]*speakerBlock {
	return map[string]*speakerBlock{
		speakerReasonMismatch: {
			code: "VOICE_NOT_VERIFIED", reason: speakerReasonMismatch,
			msgEn: "User not verified.", msgHi: "आपकी आवाज़ की पुष्टि नहीं हुई।",
			retryable: true,
		},
		speakerReasonTooShort: {
			code: "VOICE_NOT_VERIFIED", reason: speakerReasonTooShort,
			msgEn:     "User not verified. Please say the full command — at least two seconds.",
			msgHi:     "आपकी आवाज़ की पुष्टि नहीं हुई। कृपया पूरा आदेश बोलिए — कम से कम दो सेकंड।",
			retryable: true,
		},
		speakerReasonNotEnrolled: {
			code: "VOICE_ENROLLMENT_REQUIRED", reason: speakerReasonNotEnrolled,
			msgEn:     "Your voice is not recorded yet. Open Settings and record your voice to enable voice lock.",
			msgHi:     "आपकी आवाज़ अभी दर्ज नहीं है। वॉइस लॉक के लिए सेटिंग्स में अपनी आवाज़ रिकॉर्ड कीजिए।",
			retryable: false,
		},
		speakerReasonInvalid: {
			code: "VOICE_NOT_VERIFIED", reason: speakerReasonInvalid,
			msgEn: "User not verified.", msgHi: "आपकी आवाज़ की पुष्टि नहीं हुई।",
			retryable: true,
		},
		speakerReasonUnavailable: {
			code: "VOICE_UNAVAILABLE", reason: speakerReasonUnavailable,
			msgEn:     "Voice verification is unavailable right now. Try again.",
			msgHi:     "आवाज़ की जाँच अभी उपलब्ध नहीं है। फिर कोशिश कीजिए।",
			retryable: true,
		},
	}
}

// enforceSpeaker applies the hybrid policy to one dispatched turn. Nil means
// the turn may proceed to the brain; a block means it must be refused before
// Reply runs. gateOpen marks a confirmation gate the session itself opened on
// an earlier verified turn: confirming it with a short "haan" rides on that
// gate instead of demanding a fresh two-second sample.
func (s *gwSession) enforceSpeaker(audio []byte, pending *speakerPending, gateOpen bool) *speakerBlock {
	if !s.info.RequireSpeakerVerification || s.info.Dictation || len(audio) == 0 {
		return nil
	}
	metrics := s.g.metrics()
	blocks := speakerBlocks()

	if s.g.Verifier == nil {
		s.clearSpeakerTrust()
		metrics.SpeakerUnavailable()
		s.logSpeaker(speakerReasonUnavailable, SpeakerCheck{})
		return blocks[speakerReasonUnavailable]
	}

	var check SpeakerCheck
	var err error
	if pending != nil && pending.length == len(audio) {
		<-pending.done
		check, err = pending.check, pending.err
	} else {
		ctx := s.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		vctx, cancel := context.WithTimeout(ctx, speakerVerifyTimeout)
		check, err = s.g.Verifier.Verify(vctx, s.info.UserID, audio)
		cancel()
	}

	reason := check.Reason
	switch {
	case err == nil && reason == speakerReasonOK:
		s.setSpeakerTrust()
		metrics.SpeakerVerified()
		s.logSpeaker(reason, check)
		return nil

	case reason == speakerReasonTooShort:
		if s.withinSpeakerTrust() || gateOpen {
			// A short "haan" inside the trust window, or confirming a gate the
			// server opened on a verified turn.
			metrics.SpeakerVerified()
			s.logSpeaker(reason, check)
			return nil
		}
		metrics.SpeakerRejected()
		s.logSpeaker(reason, check)
		return blocks[speakerReasonTooShort]

	case reason == speakerReasonNotEnrolled:
		s.clearSpeakerTrust()
		metrics.SpeakerRejected()
		s.logSpeaker(reason, check)
		return blocks[speakerReasonNotEnrolled]

	case reason == speakerReasonMismatch || reason == speakerReasonInvalid:
		s.clearSpeakerTrust()
		metrics.SpeakerRejected()
		s.logSpeaker(reason, check)
		return blocks[reason]

	default:
		// Unavailable, malformed, timed out or an unknown reason: fail
		// closed, and make a recovered service demand a fresh verification.
		s.clearSpeakerTrust()
		metrics.SpeakerUnavailable()
		s.logSpeaker(speakerReasonUnavailable, check)
		return blocks[speakerReasonUnavailable]
	}
}

func (s *gwSession) logSpeaker(reason string, check SpeakerCheck) {
	s.g.log().Info("voice.speaker_check",
		"session_id", s.info.SessionID,
		"reason", reason,
		"score", check.Score,
		"threshold", check.Threshold,
	)
}

// sendSpeakerBlock emits the error frame existing clients already render,
// and speaks it best-effort. Verification failures never escalate to the
// typed fallback.
func (s *gwSession) sendSpeakerBlock(ctx context.Context, block *speakerBlock) {
	_ = s.sendJSON(map[string]any{
		"type":       "error",
		"code":       block.code,
		"message":    block.msgEn,
		"message_en": block.msgEn,
		"message_hi": block.msgHi,
		"retryable":  block.retryable,
		"escalate":   false,
	})
	if s.pool != nil {
		_ = s.speak(ctx, block.spoken(s.info.Language))
	}
}
