// Command wsprobe verifies the authenticated /ws/voice upgrade and waits for the
// gateway's first `ready` frame. It is used by scripts/cutover-verify.sh.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/coder/websocket"
)

func main() {
	url := flag.String("url", "ws://127.0.0.1:8080/ws/voice", "voice WebSocket URL")
	cookie := flag.String("cookie", "", "session cookie header value")
	timeout := flag.Duration("timeout", 20*time.Second, "overall timeout")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	opts := &websocket.DialOptions{CompressionMode: websocket.CompressionDisabled}
	if *cookie != "" {
		opts.HTTPHeader = http.Header{"Cookie": []string{*cookie}}
	}

	conn, resp, err := websocket.Dial(ctx, *url, opts)
	if err != nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		slog.Error("wsprobe: dial failed", "status", status, "err", err)
		os.Exit(1)
	}
	defer conn.CloseNow()
	conn.SetReadLimit(1 << 20)

	_, data, err := conn.Read(ctx)
	if err != nil {
		slog.Error("wsprobe: no frame", "err", err)
		os.Exit(1)
	}

	var frame struct {
		Type      string `json:"type"`
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(data, &frame); err != nil {
		slog.Error("wsprobe: bad frame", "err", err)
		os.Exit(1)
	}
	if frame.Type != "ready" {
		slog.Error("wsprobe: unexpected frame", "type", frame.Type)
		os.Exit(1)
	}
	fmt.Printf("ready session=%s\n", frame.SessionID)
}
