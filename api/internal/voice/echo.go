package voice

import (
	"sync"
	"time"
)

// EchoGate decides whether inbound microphone audio must be discarded because
// the bot is currently speaking.
//
// This is required, not optional. The STT socket is persistent and the bot's own
// voice comes out of a speaker a few centimetres from the microphone. Without
// gating, the recogniser transcribes the bot, which produces a speech-start
// event, which cancels the bot, which produces another turn, forever.
//
// Two signals are combined here:
//   - the playback deadline (the end of the audio the client is playing), and
//   - a tail: the room keeps ringing after playback stops, and the client's
//     playback buffer is not sample-accurate with the server's clock.
type EchoGate struct {
	// Tail is how long after playback the microphone stays muted.
	Tail time.Duration
}

// DefaultTail is deliberately generous. A missed 250ms of the owner's speech is
// recoverable (they will repeat, or the transcript loses a syllable); a bot that
// transcribes itself is not.
const DefaultTail = 250 * time.Millisecond

// ShouldDrop reports whether a captured frame at now must be discarded.
// playingUntil is the deadline reported by the audio gateway; the zero value
// means nothing is playing.
func (g EchoGate) ShouldDrop(now, playingUntil time.Time) bool {
	if playingUntil.IsZero() {
		return false
	}
	tail := g.Tail
	if tail <= 0 {
		tail = DefaultTail
	}
	return now.Before(playingUntil.Add(tail))
}

// Speaker tracks the playback deadline for one session. It is the mutable
// counterpart of EchoGate and is safe for concurrent use.
type Speaker struct {
	mu  sync.Mutex
	now func() time.Time
	// until is the end of the audio currently queued on the client.
	until time.Time
	Tail  time.Duration
}

func NewSpeaker(tail time.Duration) *Speaker {
	if tail <= 0 {
		tail = DefaultTail
	}
	return &Speaker{now: func() time.Time { return time.Now() }, Tail: tail}
}

// Queue marks that audio will be playing until deadline. The gateway calls it
// whenever it hands a TTS sentence to the client.
func (s *Speaker) Queue(deadline time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if deadline.After(s.until) {
		s.until = deadline
	}
}

// Stopped marks playback as finished now. The tail still applies, which is what
// covers the ring-out.
func (s *Speaker) Stopped() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.until = s.now()
}

// DropMic reports whether an inbound frame should be discarded right now.
func (s *Speaker) DropMic() bool {
	s.mu.Lock()
	until := s.until
	s.mu.Unlock()
	return EchoGate{Tail: s.Tail}.ShouldDrop(s.now(), until)
}

// Flush clears the gate immediately, tail included. It is called when the user
// has provably started speaking (an explicit barge-in), because at that moment
// muting the microphone is exactly the wrong thing to do.
func (s *Speaker) Flush() {
	s.mu.Lock()
	s.until = time.Time{}
	s.mu.Unlock()
}

// FlushWithTail clears the queue but keeps the gate closed for one tail
// period. The first burst after a barge-in is the most echo-suspect audio in
// the whole session: it is whatever the VAD collected while the assistant was
// speaking, which is all too often the assistant's own voice leaking through
// the speakers. A genuine interruption continues talking after the bot stops,
// and that fresh speech is captured normally.
func (s *Speaker) FlushWithTail(tail time.Duration) {
	s.mu.Lock()
	s.until = s.now().Add(tail)
	s.mu.Unlock()
}

// Speaking reports whether audio is currently queued (tail excluded). The turn
// loop uses it to decide whether a speech-start event is a real barge-in.
func (s *Speaker) Speaking() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now().Before(s.until)
}
