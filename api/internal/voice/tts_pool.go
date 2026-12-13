package voice

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"vocalflow/api/internal/tts"
)

// defaultTTSPingInterval keeps pooled sockets ahead of Sarvam's 60-second
// idle close. Without it, a spare dialled at session start is dead by the
// time the owner speaks again a minute later.
const defaultTTSPingInterval = 25 * time.Second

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

	mu           sync.Mutex
	active       *tts.Session
	spare        *tts.Session
	closed       bool
	pingInterval time.Duration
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
	go p.keepalive(sess)
	return sess, nil
}

// keepalive pings one pooled socket until it dies or is closed, so a spare
// dialled at session start is still usable a minute (or ten) later.
func (p *ttsPool) keepalive(sess *tts.Session) {
	interval := p.pingInterval
	if interval <= 0 {
		interval = defaultTTSPingInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-sess.Done():
			return
		case <-ticker.C:
			if err := sess.Ping(); err != nil {
				return
			}
		}
	}
}

func alive(sess *tts.Session) bool {
	if sess == nil {
		return false
	}
	select {
	case <-sess.Done():
		return false
	default:
		return true
	}
}

// Active returns a live synthesis socket, replacing any that died while the
// pool sat idle (the server closes sockets after 60 s of silence) and
// dialling one if the pool has none.
func (p *ttsPool) Active() (*tts.Session, error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, context.Canceled
	}
	if alive(p.active) {
		active := p.active
		p.mu.Unlock()
		return active, nil
	}
	deadActive, deadSpare := p.active, p.spare
	p.active, p.spare = nil, nil
	if alive(deadSpare) {
		p.active = deadSpare
		p.mu.Unlock()
		if deadActive != nil {
			deadActive.Close()
		}
		go p.replenish()
		return deadSpare, nil
	}
	p.mu.Unlock()
	if deadActive != nil {
		deadActive.Close()
	}
	if deadSpare != nil {
		deadSpare.Close()
	}

	sess, err := p.dial()
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		sess.Close()
		return nil, context.Canceled
	}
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
