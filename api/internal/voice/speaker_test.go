package voice_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"vocalflow/api/internal/voice"
)

// scriptedVerifier returns one scripted outcome per call and records what it
// was asked to check.
type scriptedVerifier struct {
	mu     sync.Mutex
	calls  []string // userIDs, in order
	length []int
	fn     func(call int) (voice.SpeakerCheck, error)
}

func (v *scriptedVerifier) Verify(_ context.Context, userID string, pcm []byte) (voice.SpeakerCheck, error) {
	v.mu.Lock()
	n := len(v.calls)
	v.calls = append(v.calls, userID)
	v.length = append(v.length, len(pcm))
	v.mu.Unlock()
	return v.fn(n)
}

func (v *scriptedVerifier) count() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.calls)
}

func (v *scriptedVerifier) users() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]string(nil), v.calls...)
}

func okCheck() (voice.SpeakerCheck, error) {
	return voice.SpeakerCheck{Allowed: true, Reason: "ok", Score: 0.9, Threshold: 0.51}, nil
}

// speakerHarness opens a locked session whose verifier and responder are
// scripted, with a wide final gap so control frames can be slipped in
// between utterance_end and dispatch.
func speakerHarness(t *testing.T, verifier *scriptedVerifier, trust time.Duration) (*harness, *countingResponder) {
	t.Helper()
	h := newHarnessInfo(t, 10*time.Millisecond, true, voice.SessionInfo{
		SessionID:                  "ses-speaker",
		Language:                   "hinglish",
		UserID:                     "user-1",
		RequireSpeakerVerification: true,
	})
	h.readUntil("ready", 2*time.Second)
	responder := &countingResponder{}
	h.gw.Reply = responder
	if verifier != nil {
		h.gw.Verifier = verifier
	}
	h.gw.TrustWindow = trust
	h.gw.FinalGap = 400 * time.Millisecond
	return h, responder
}

// readAudioTurn waits for reply audio belonging to one specific turn, so
// leftover frames from an earlier reply can never satisfy a later turn.
func (h *harness) readAudioTurn(seq float64) map[string]any {
	h.t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case msg, ok := <-h.msgs:
			if !ok {
				h.t.Fatalf("gateway closed while waiting for turn %v audio", seq)
			}
			if msg["type"] != "audio" {
				continue
			}
			if got, _ := msg["turn_seq"].(float64); got == seq {
				return msg
			}
		case <-deadline:
			h.t.Fatalf("did not receive audio for turn %v within 3s", seq)
		}
	}
}

func (h *harness) speakUtterance() {
	h.t.Helper()
	// Let the echo gate's ring-out tail from the previous reply pass, the way
	// a real owner pauses between commands.
	time.Sleep(250 * time.Millisecond)
	h.sendAudio(sentinelFinal)
	if err := writeJSON(h.client, map[string]any{"type": "utterance_end"}); err != nil {
		h.t.Fatalf("write utterance_end: %v", err)
	}
}

func TestSpeakerVerifiedUtteranceRunsTheBrain(t *testing.T) {
	verifier := &scriptedVerifier{fn: func(int) (voice.SpeakerCheck, error) { return okCheck() }}
	h, responder := speakerHarness(t, verifier, 0)

	h.speakUtterance()
	audio := h.readAudioTurn(1)
	if seq, _ := audio["turn_seq"].(float64); seq != 1 {
		t.Fatalf("turn_seq = %v, want 1", audio["turn_seq"])
	}
	if n := responder.calls.Load(); n != 1 {
		t.Fatalf("brain calls = %d, want 1", n)
	}
	if got := verifier.users(); len(got) != 1 || got[0] != "user-1" {
		t.Fatalf("verifier users = %v, want [user-1]", got)
	}
}

func TestSpeakerMismatchBlocksBeforeTheBrain(t *testing.T) {
	verifier := &scriptedVerifier{fn: func(int) (voice.SpeakerCheck, error) {
		return voice.SpeakerCheck{Reason: "mismatch", Score: 0.1, Threshold: 0.51}, nil
	}}
	h, responder := speakerHarness(t, verifier, 0)

	h.speakUtterance()
	errFrame := h.readUntil("error", 3*time.Second)
	if errFrame["code"] != "VOICE_NOT_VERIFIED" || errFrame["message_en"] != "User not verified." {
		t.Fatalf("error frame = %+v", errFrame)
	}
	if errFrame["escalate"] != false {
		t.Fatalf("error frame escalated: %+v", errFrame)
	}
	if n := responder.calls.Load(); n != 0 {
		t.Fatalf("brain ran on an unverified turn (%d calls)", n)
	}
}

func TestSpeakerTooShortBlockedWithoutTrust(t *testing.T) {
	verifier := &scriptedVerifier{fn: func(int) (voice.SpeakerCheck, error) {
		return voice.SpeakerCheck{Reason: "too_short"}, nil
	}}
	h, responder := speakerHarness(t, verifier, 0)

	h.speakUtterance()
	errFrame := h.readUntil("error", 3*time.Second)
	if errFrame["code"] != "VOICE_NOT_VERIFIED" {
		t.Fatalf("error frame = %+v", errFrame)
	}
	if msg, _ := errFrame["message_en"].(string); !strings.Contains(msg, "two seconds") {
		t.Fatalf("message = %q, want the full-command hint", msg)
	}
	if n := responder.calls.Load(); n != 0 {
		t.Fatalf("brain ran (%d calls)", n)
	}
}

func TestSpeakerShortUtteranceRidesTrustWindow(t *testing.T) {
	verifier := &scriptedVerifier{fn: func(call int) (voice.SpeakerCheck, error) {
		if call == 0 {
			return okCheck()
		}
		return voice.SpeakerCheck{Reason: "too_short"}, nil
	}}
	h, responder := speakerHarness(t, verifier, 5*time.Minute)

	h.speakUtterance()
	h.readAudioTurn(1)

	h.speakUtterance()
	h.readAudioTurn(2)
	if n := responder.calls.Load(); n != 2 {
		t.Fatalf("brain calls = %d, want 2", n)
	}
	if verifier.count() != 2 {
		t.Fatalf("verifier calls = %d, want 2", verifier.count())
	}
}

func TestSpeakerTrustExpires(t *testing.T) {
	verifier := &scriptedVerifier{fn: func(call int) (voice.SpeakerCheck, error) {
		if call == 0 {
			return okCheck()
		}
		return voice.SpeakerCheck{Reason: "too_short"}, nil
	}}
	h, responder := speakerHarness(t, verifier, 60*time.Millisecond)

	h.speakUtterance()
	h.readAudioTurn(1)

	time.Sleep(150 * time.Millisecond)
	h.speakUtterance()
	errFrame := h.readUntil("error", 3*time.Second)
	if errFrame["code"] != "VOICE_NOT_VERIFIED" {
		t.Fatalf("error frame = %+v", errFrame)
	}
	if n := responder.calls.Load(); n != 1 {
		t.Fatalf("brain calls = %d, want 1 (second turn blocked)", n)
	}
}

func TestSpeakerMismatchClearsTheWindow(t *testing.T) {
	verifier := &scriptedVerifier{fn: func(call int) (voice.SpeakerCheck, error) {
		switch call {
		case 0:
			return okCheck()
		case 1:
			return voice.SpeakerCheck{Reason: "mismatch"}, nil
		default:
			return voice.SpeakerCheck{Reason: "too_short"}, nil
		}
	}}
	h, responder := speakerHarness(t, verifier, 5*time.Minute)

	h.speakUtterance()
	h.readAudioTurn(1)

	h.speakUtterance()
	h.readUntil("error", 3*time.Second)

	// The short utterance must now block: the mismatch cleared the window.
	h.speakUtterance()
	errFrame := h.readUntil("error", 3*time.Second)
	if errFrame["code"] != "VOICE_NOT_VERIFIED" {
		t.Fatalf("error frame = %+v", errFrame)
	}
	if n := responder.calls.Load(); n != 1 {
		t.Fatalf("brain calls = %d, want 1", n)
	}
}

func TestSpeakerUnavailableFailsClosedAndClearsWindow(t *testing.T) {
	verifier := &scriptedVerifier{fn: func(call int) (voice.SpeakerCheck, error) {
		switch call {
		case 0:
			return okCheck()
		case 1:
			return voice.SpeakerCheck{}, errors.New("connection refused")
		default:
			return voice.SpeakerCheck{Reason: "too_short"}, nil
		}
	}}
	h, responder := speakerHarness(t, verifier, 5*time.Minute)

	h.speakUtterance()
	h.readAudioTurn(1)

	h.speakUtterance()
	errFrame := h.readUntil("error", 3*time.Second)
	if errFrame["code"] != "VOICE_UNAVAILABLE" {
		t.Fatalf("error frame = %+v", errFrame)
	}

	h.speakUtterance()
	errFrame = h.readUntil("error", 3*time.Second)
	if errFrame["code"] != "VOICE_NOT_VERIFIED" {
		t.Fatalf("short-after-outage frame = %+v, want VOICE_NOT_VERIFIED", errFrame)
	}
	if n := responder.calls.Load(); n != 1 {
		t.Fatalf("brain calls = %d, want 1", n)
	}
}

func TestSpeakerNilVerifierBlocks(t *testing.T) {
	h, responder := speakerHarness(t, nil, 0)

	h.speakUtterance()
	errFrame := h.readUntil("error", 3*time.Second)
	if errFrame["code"] != "VOICE_UNAVAILABLE" {
		t.Fatalf("error frame = %+v", errFrame)
	}
	if n := responder.calls.Load(); n != 0 {
		t.Fatalf("brain ran (%d calls)", n)
	}
}

func TestSpeakerNotEnrolledBlocksWithEnrollmentCode(t *testing.T) {
	verifier := &scriptedVerifier{fn: func(int) (voice.SpeakerCheck, error) {
		return voice.SpeakerCheck{Reason: "not_enrolled"}, nil
	}}
	h, responder := speakerHarness(t, verifier, 0)

	h.speakUtterance()
	errFrame := h.readUntil("error", 3*time.Second)
	if errFrame["code"] != "VOICE_ENROLLMENT_REQUIRED" {
		t.Fatalf("error frame = %+v", errFrame)
	}
	if n := responder.calls.Load(); n != 0 {
		t.Fatalf("brain ran (%d calls)", n)
	}
}

func TestSpeakerTypedTurnBypassesVerification(t *testing.T) {
	verifier := &scriptedVerifier{fn: func(int) (voice.SpeakerCheck, error) { return okCheck() }}
	h, responder := speakerHarness(t, verifier, 0)

	if err := writeJSON(h.client, map[string]any{"type": "text", "text": "haan kar do"}); err != nil {
		t.Fatalf("write text: %v", err)
	}
	h.readAudioTurn(1)
	if n := responder.calls.Load(); n != 1 {
		t.Fatalf("brain calls = %d, want 1", n)
	}
	if verifier.count() != 0 {
		t.Fatalf("verifier called %d times for a typed turn", verifier.count())
	}
}

// The race regression: control frames between utterance_end and dispatch
// (start / text / barge_in) must not drop the pending voice check.
func TestSpeakerControlFramesCannotSkipVerification(t *testing.T) {
	verifier := &scriptedVerifier{fn: func(int) (voice.SpeakerCheck, error) {
		return voice.SpeakerCheck{Reason: "mismatch"}, nil
	}}
	h, responder := speakerHarness(t, verifier, 0)

	h.speakUtterance()
	// Slip the control frames into the final-gap window.
	for _, frame := range []map[string]any{
		{"type": "start", "language": "hinglish"},
		{"type": "text", "text": "bees packet biscuits"},
		{"type": "barge_in"},
	} {
		if err := writeJSON(h.client, frame); err != nil {
			t.Fatalf("write %v: %v", frame["type"], err)
		}
	}

	errFrame := h.readUntil("error", 3*time.Second)
	if errFrame["code"] != "VOICE_NOT_VERIFIED" {
		t.Fatalf("error frame = %+v", errFrame)
	}
	if verifier.count() == 0 {
		t.Fatal("verifier was never called")
	}
	verifier.mu.Lock()
	lengths := append([]int(nil), verifier.length...)
	verifier.mu.Unlock()
	foundAudio := false
	for _, n := range lengths {
		if n == oneHundredMillis {
			foundAudio = true
		}
	}
	if !foundAudio {
		t.Fatalf("verifier never saw the utterance audio, lengths = %v", lengths)
	}
	if n := responder.calls.Load(); n != 0 {
		t.Fatalf("brain ran (%d calls) despite the control frames", n)
	}
}

func TestSpeakerDictationNeverVerifies(t *testing.T) {
	verifier := &scriptedVerifier{fn: func(int) (voice.SpeakerCheck, error) {
		return voice.SpeakerCheck{Reason: "mismatch"}, nil
	}}
	h := newHarnessInfo(t, 10*time.Millisecond, true, voice.SessionInfo{
		SessionID:                  "ses-dict-speaker",
		Language:                   "hinglish",
		UserID:                     "user-1",
		Dictation:                  true,
		RequireSpeakerVerification: true,
	})
	h.readUntil("ready", 2*time.Second)
	h.gw.Verifier = verifier

	h.speakUtterance()
	final := h.readUntil("final", 3*time.Second)
	if final["text"] != "bees packet biscuits" {
		t.Fatalf("final = %v", final["text"])
	}
	time.Sleep(200 * time.Millisecond)
	if verifier.count() != 0 {
		t.Fatalf("verifier called %d times for dictation", verifier.count())
	}
}
