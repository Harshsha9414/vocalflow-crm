// Load test for the voice turn machine. It drives typed turns (no STT), which
// is what the turn manager, Mongo and Redis actually pay for. STT concurrency is
// measured separately because the recogniser is deliberately serialised.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/coder/websocket"
)

func main() {
	base := flag.String("base", "http://localhost:8081", "API base URL")
	conns := flag.Int("conns", 50, "concurrent WebSocket connections")
	turns := flag.Int("turns", 5, "turns per connection")
	text := flag.String("text", "aaj ki sale kitni hui", "utterance to send")
	flag.Parse()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 20 * time.Second}

	email := fmt.Sprintf("load+%d@vocalflow.test", time.Now().UnixNano())
	mustPost(client, *base+"/v1/auth/signup", map[string]any{
		"email": email, "password": "password123", "name": "Load Tester",
		"consent_accepted": true, "consent_version": "2026-11-28",
	})
	for _, patch := range []map[string]any{
		{"ui_language": "hi"}, {"name": "Load Shop"}, {"industry": "kirana"}, {"upi_deferred": true},
	} {
		mustPatch(client, *base+"/v1/me/business", patch)
	}

	var (
		mu        sync.Mutex
		latencies []time.Duration
		failures  int
		wg        sync.WaitGroup
	)

	start := time.Now()
	for i := 0; i < *conns; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ws, _, err := websocket.Dial(context.Background(), wsURL(*base), &websocket.DialOptions{
				HTTPClient: client,
				HTTPHeader: http.Header{"Origin": []string{"http://localhost:3000"}},
			})
			if err != nil {
				mu.Lock()
				failures++
				mu.Unlock()
				return
			}
			defer ws.CloseNow()

			if err := readType(ws, "ready"); err != nil {
				mu.Lock()
				failures++
				mu.Unlock()
				return
			}

			for t := 0; t < *turns; t++ {
				t0 := time.Now()
				if err := writeJSON(ws, map[string]any{"type": "text", "text": *text}); err != nil {
					mu.Lock()
					failures++
					mu.Unlock()
					return
				}
				if err := readAny(ws, "answer", "error"); err != nil {
					mu.Lock()
					failures++
					mu.Unlock()
					return
				}
				d := time.Since(t0)

				mu.Lock()
				latencies = append(latencies, d)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	elapsed := time.Since(start)

	pct := func(p float64) time.Duration {
		if len(latencies) == 0 {
			return 0
		}
		idx := int(float64(len(latencies)-1) * p)
		return latencies[idx]
	}

	sort.Slice(latencies, func(a, b int) bool { return latencies[a] < latencies[b] })

	fmt.Printf("connections: %d · turns/conn: %d · total turns: %d\n", *conns, *turns, *conns**turns)
	fmt.Printf("elapsed: %s · failures: %d\n", elapsed.Round(time.Millisecond), failures)
	if len(latencies) > 0 {
		fmt.Printf("p50: %s · p95: %s · p99: %s · max: %s\n",
			pct(0.50).Round(time.Millisecond), pct(0.95).Round(time.Millisecond),
			pct(0.99).Round(time.Millisecond), latencies[len(latencies)-1].Round(time.Millisecond))
	}
	if failures > 0 || len(latencies) == 0 {
		os.Exit(1)
	}
}

func wsURL(base string) string {
	if len(base) > 4 && base[:4] == "http" {
		return "ws" + base[4:] + "/ws/voice"
	}
	return base + "/ws/voice"
}

func writeJSON(ws *websocket.Conn, v any) error {
	b, _ := json.Marshal(v)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return ws.Write(ctx, websocket.MessageText, b)
}

func readUntil(ws *websocket.Conn, want string) error {
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		typ, data, err := ws.Read(ctx)
		cancel()
		if err != nil {
			return err
		}
		if typ != websocket.MessageText {
			continue
		}
		var m map[string]any
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		if m["type"] == want {
			return nil
		}
		if m["type"] == "error" && want != "error" {
			return fmt.Errorf("server error: %s", data)
		}
	}
}

func readType(ws *websocket.Conn, want string) error { return readUntil(ws, want) }

func readAny(ws *websocket.Conn, types ...string) error {
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		typ, data, err := ws.Read(ctx)
		cancel()
		if err != nil {
			return err
		}
		if typ != websocket.MessageText {
			continue
		}
		var m map[string]any
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		for _, t := range types {
			if m["type"] == t {
				return nil
			}
		}
	}
}

func mustPost(c *http.Client, url string, body any) {
	b, _ := json.Marshal(body)
	res, err := c.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		panic(err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		raw, _ := io.ReadAll(res.Body)
		panic(fmt.Sprintf("%s -> %d %s", url, res.StatusCode, raw))
	}
}

func mustPatch(c *http.Client, url string, body any) {
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPatch, url, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	res, err := c.Do(req)
	if err != nil {
		panic(err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		raw, _ := io.ReadAll(res.Body)
		panic(fmt.Sprintf("%s -> %d %s", url, res.StatusCode, raw))
	}
}
