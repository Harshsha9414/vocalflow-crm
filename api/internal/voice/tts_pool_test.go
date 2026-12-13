package voice

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"vocalflow/api/internal/tts"
)

// fakeTTSServer accepts synthesis sockets, counts dials and pings, and can
// kill the first socket to model a server-side idle close.
type fakeTTSServer struct {
	srv   *httptest.Server
	dials atomic.Int32
	pings atomic.Int32
	kill1 atomic.Bool
}

func newFakeTTSServer(t *testing.T) *fakeTTSServer {
	t.Helper()
	f := &fakeTTSServer{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer c.CloseNow()
		n := f.dials.Add(1)
		for {
			typ, data, err := c.Read(r.Context())
			if err != nil {
				return
			}
			if typ != websocket.MessageText {
				continue
			}
			var msg struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(data, &msg) != nil {
				continue
			}
			switch msg.Type {
			case "ping":
				f.pings.Add(1)
			case "config":
				if f.kill1.Load() && n == 1 {
					// Model Sarvam closing an idle socket: vanish without a
					// goodbye so the client read pump exits.
					return
				}
			}
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeTTSServer) url() string { return "ws" + strings.TrimPrefix(f.srv.URL, "http") }

func testPool(t *testing.T, f *fakeTTSServer, pingInterval time.Duration) *ttsPool {
	t.Helper()
	return &ttsPool{
		client:       tts.NewClientWithURL("test-key", "", f.url()),
		opts:         tts.Options{Language: "hi-IN", SampleRate: 16000, Codec: "linear16"},
		ctx:          context.Background(),
		log:          slog.New(slog.NewTextHandler(io.Discard, nil)),
		install:      func(*tts.Session) {},
		pingInterval: pingInterval,
	}
}

// Idle pooled sockets must be pinged, or the server's 60-second silence
// timeout kills them before the next reply (the reproduced failure).
func TestTTSPoolKeepalivePingsIdleSocket(t *testing.T) {
	f := newFakeTTSServer(t)
	p := testPool(t, f, 10*time.Millisecond)

	sess, err := p.dial()
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer sess.Close()

	deadline := time.Now().Add(2 * time.Second)
	for f.pings.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := f.pings.Load(); got < 3 {
		t.Fatalf("pings received = %d, want at least 3 (keepalive not running)", got)
	}
}

// A socket that died while idle must never be handed to a turn: Active
// replaces it with a fresh dial.
func TestTTSPoolActiveReplacesDeadSocket(t *testing.T) {
	f := newFakeTTSServer(t)
	f.kill1.Store(true)
	p := testPool(t, f, time.Hour)

	dead, err := p.dial()
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	p.mu.Lock()
	p.active = dead
	p.mu.Unlock()

	select {
	case <-dead.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("server-killed socket never signalled Done")
	}

	sess, err := p.Active()
	if err != nil {
		t.Fatalf("Active: %v", err)
	}
	defer sess.Close()
	if sess == dead {
		t.Fatal("Active returned the dead socket")
	}
	select {
	case <-sess.Done():
		t.Fatal("replacement socket is already dead")
	default:
	}
	if got := f.dials.Load(); got < 2 {
		t.Fatalf("server dials = %d, want at least 2 (a replacement was dialled)", got)
	}
}
