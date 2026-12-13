package voice

import (
	"context"
	"log/slog"
	"sync"

	"vocalflow/api/internal/tts"
)

// ttsPool keeps one active and one pre-dialled synthesis socket for a session.
//
// Barge-in closes the interrupted socket. Without a spare, the next reply would
// pay the 200–300 ms handshake; with one, the promotion is instant and the
// replacement is dialled in the background while the owner is still talking.
type ttsPool struct {
	client  *tts.Client
	opts    tts.Options
	ctx     context.Context
	log     *slog.Logger
	install func(*tts.Session)

	mu     sync.Mutex
	active *tts.Session
	spare  *tts.Session
	closed bool
}

func newTTSPool(ctx context.Context, client *tts.Client, opts tts.Options, onAudio func(tts.Chunk), log *slog.Logger) (*ttsPool, error) {
	if log == nil {
		log = slog.Default()
	}
	p := &ttsPool{
		client: client,
		opts:   opts,
		ctx:    ctx,
		log:    log,
		install: func(s *tts.Session) {
			s.OnAudio(onAudio)
		},
	}

	active, err := p.dial()
	if err != nil {
		return nil, err
	}
	p.active = active

	// The spare is an optimisation: a failure here must not fail the session.
	if spare, err := p.dial(); err == nil {
		p.spare = spare
	} else {
		log.Warn("voice: could not pre-dial a spare tts socket", "err", err)
	}
	return p, nil
}

func (p *ttsPool) dial() (*tts.Session, error) {
	sess, err := p.client.Dial(p.ctx, p.opts)
	if err != nil {
		return nil, err
	}
	p.install(sess)
	return sess, nil
}

// Active returns the current synthesis socket, dialling one if the pool has
// none (for example after a failed replenish).
func (p *ttsPool) Active() (*tts.Session, error) {
	p.mu.Lock()
	active := p.active
	closed := p.closed
	p.mu.Unlock()

	if active != nil {
		return active, nil
	}
	if closed {
		return nil, context.Canceled
	}

	sess, err := p.dial()
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	if p.active == nil {
		p.active = sess
		p.mu.Unlock()
		return sess, nil
	}
	existing := p.active
	p.mu.Unlock()
	sess.Close()
	return existing, nil
}

// Interrupt closes the speaking socket and promotes the spare.
func (p *ttsPool) Interrupt() {
	p.mu.Lock()
	old := p.active
	p.active = p.spare
	p.spare = nil
	closed := p.closed
	p.mu.Unlock()

	if old != nil {
		old.Close()
	}
	if closed {
		if p.active != nil {
			p.active.Close()
		}
		return
	}

	// Refill the spare without blocking the interruption.
	go p.replenish()
}

func (p *ttsPool) replenish() {
	sess, err := p.dial()
	if err != nil {
		p.log.Warn("voice: spare tts dial failed", "err", err)
		return
	}

	p.mu.Lock()
	if p.closed || p.spare != nil {
		p.mu.Unlock()
		sess.Close()
		return
	}
	p.spare = sess
	p.mu.Unlock()
}

func (p *ttsPool) Close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	active, spare := p.active, p.spare
	p.active, p.spare = nil, nil
	p.mu.Unlock()

	if active != nil {
		active.Close()
	}
	if spare != nil {
		spare.Close()
	}
}

// pcm16 converts little-endian PCM16 bytes from the browser into samples.
func pcm16(data []byte) []int16 {
	n := len(data) / 2
	out := make([]int16, n)
	for i := 0; i < n; i++ {
		out[i] = int16(data[i*2]) | int16(data[i*2+1])<<8
	}
	return out
}
