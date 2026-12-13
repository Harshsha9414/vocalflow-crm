package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"time"

	"github.com/coder/websocket"

	"vocalflow/api/internal/audio"
	"vocalflow/api/internal/stt"
	"vocalflow/api/internal/tts"
	"vocalflow/api/internal/voice"
)

// runConverse drives the Phase 1 gateway against the real Sarvam sockets with a
// recorded clip standing in for the microphone. It is the live counterpart of
// TestGatewayFullDuplexAndBargeIn: the protocol logic is covered by fakes, and
// this proves the same loop against the vendors.
func runConverse(args []string) error {
	fs := flag.NewFlagSet("converse", flag.ContinueOnError)
	file := fs.String("file", "../eval/bill-01.wav", "16 kHz mono WAV to stream as microphone input")
	text := fs.String("text", "", "skip audio and send this as a typed turn")
	bargeAfter := fs.Duration("barge", 0, "send a barge-in this long after the first audio frame")
	bargeIn := fs.Bool("barge-in", false, "use the client barge_in control (default: server VAD)")
	timeout := fs.Duration("timeout", 25*time.Second, "how long to wait for a reply")
	if err := fs.Parse(args); err != nil {
		return err
	}

	key := os.Getenv("SARVAM_API_KEY")
	if key == "" {
		return fmt.Errorf("SARVAM_API_KEY is not set")
	}

	live := stt.NewSarvamLive(key, os.Getenv("SARVAM_MODEL"), stt.SarvamLiveConfig{
		Mode:      "codemix",
		SilenceMS: 500,
	})

	// The echo gate only makes sense when the transport can also send barge_in.
	gate := *bargeIn
	speaker := tts.SpeakerForLanguage("hinglish")

	gw := &voice.Gateway{
		Manager:  voice.NewManager(voice.NewMemStore()),
		STT:      live,
		TTS:      tts.NewClient(key, os.Getenv("SARVAM_TTS_MODEL")),
		Reply:    voice.TemplateResponder{},
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		FinalGap: 700 * time.Millisecond,
		EchoGate: &gate,
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer c.CloseNow()
		_ = gw.Serve(r.Context(), c, voice.SessionInfo{SessionID: "live", Language: "hinglish"})
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), *timeout+15*time.Second)
	defer cancel()

	client, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		return err
	}
	defer client.CloseNow()
	client.SetReadLimit(8 << 20)

	msgs := make(chan map[string]any, 64)
	go func() {
		defer close(msgs)
		for {
			_, data, err := client.Read(ctx)
			if err != nil {
				if ctx.Err() == nil {
					fmt.Printf("client   read ended: %v\n", err)
				}
				return
			}
			var m map[string]any
			if err := json.Unmarshal(data, &m); err == nil {
				select {
				case msgs <- m:
				case <-ctx.Done():
					return
				}
			}
		}
	}()

	fmt.Printf("speaker  %s\n", speaker)

	if *text != "" {
		return typedTurn(client, msgs, *text, *timeout)
	}

	pcm, rate, err := audio.ReadPCM16(*file)
	if err != nil {
		return err
	}
	if rate != 16000 {
		return fmt.Errorf("%s is %dHz; 16000 is required", *file, rate)
	}

	started := time.Now()
	firstAudio := time.Duration(0)
	var audioBytes int
	barged := false
	var flushedSeq float64
	var stale int
	flushAt := time.Time{}

	for i := 0; i < len(pcm); i += 1600 {
		end := i + 1600
		if end > len(pcm) {
			end = len(pcm)
		}
		buf := make([]byte, (end-i)*2)
		for j := i; j < end; j++ {
			buf[(j-i)*2] = byte(pcm[j])
			buf[(j-i)*2+1] = byte(uint16(pcm[j]) >> 8)
		}
		writeCtx, wcancel := context.WithTimeout(ctx, 3*time.Second)
		err := client.Write(writeCtx, websocket.MessageBinary, buf)
		wcancel()
		if err != nil {
			return fmt.Errorf("write audio: %w", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	streamed := time.Since(started)
	fmt.Printf("streamed %.1fs of audio in %s\n", float64(len(pcm))/16000, streamed.Round(time.Millisecond))

	deadline := time.After(*timeout)
	for {
		select {
		case msg, ok := <-msgs:
			if !ok {
				return fmt.Errorf("socket closed before a reply")
			}
			switch msg["type"] {
			case "final":
				fmt.Printf("final    %v\n", msg["text"])
			case "audio":
				if barged {
					if seq, _ := msg["turn_seq"].(float64); seq <= flushedSeq {
						stale++
					}
				}
				if firstAudio == 0 {
					firstAudio = time.Since(started)
					fmt.Printf("audio    first frame %s after streaming began\n", firstAudio.Round(time.Millisecond))
					if *bargeAfter > 0 {
						go func() {
							time.Sleep(*bargeAfter)
							if *bargeIn {
								_ = writeJSONMsg(client, map[string]any{"type": "barge_in"})
							}
						}()
					}
				}
				if raw, err := base64.StdEncoding.DecodeString(msg["audio"].(string)); err == nil {
					audioBytes += len(raw)
				}
			case "flush_audio":
				fmt.Printf("barge    flush_audio turn_seq=%v\n", msg["turn_seq"])
				barged = true
				flushedSeq, _ = msg["turn_seq"].(float64)
				flushAt = time.Now()
			case "error":
				fmt.Printf("error    %v: %v\n", msg["code"], msg["message"])
			case "idle":
				fmt.Printf("reply    %.2fs of speech, %d bytes total\n", float64(audioBytes)/float64(16000*2), audioBytes)
				if *bargeAfter > 0 && !barged {
					return fmt.Errorf("barge-in was requested but no flush arrived")
				}
				if barged {
					return reportBarge(stale)
				}
				return nil
			}
		case <-time.After(50 * time.Millisecond):
			if barged && time.Since(flushAt) > 800*time.Millisecond {
				return reportBarge(stale)
			}
		case <-deadline:
			if audioBytes > 0 {
				fmt.Printf("reply    %.2fs of speech before the deadline\n", float64(audioBytes)/float64(16000*2))
				return nil
			}
			return fmt.Errorf("no reply within %s", *timeout)
		}
	}
}

func typedTurn(client *websocket.Conn, msgs chan map[string]any, text string, timeout time.Duration) error {
	if err := writeJSONMsg(client, map[string]any{"type": "text", "text": text}); err != nil {
		return err
	}
	var audioBytes int
	deadline := time.After(timeout)
	for {
		select {
		case msg, ok := <-msgs:
			if !ok {
				return fmt.Errorf("socket closed")
			}
			switch msg["type"] {
			case "final":
				fmt.Printf("final    %v\n", msg["text"])
			case "audio":
				if raw, err := base64.StdEncoding.DecodeString(msg["audio"].(string)); err == nil {
					audioBytes += len(raw)
				}
			case "idle":
				fmt.Printf("reply    %.2fs of speech\n", float64(audioBytes)/float64(16000*2))
				return nil
			case "error":
				return fmt.Errorf("%v: %v", msg["code"], msg["message"])
			}
		case <-deadline:
			return fmt.Errorf("no reply within %s", timeout)
		}
	}
}

func writeJSONMsg(c *websocket.Conn, v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return c.Write(ctx, websocket.MessageText, payload)
}

// reportBarge turns the drain phase into a verdict: after a flush, no frame from
// the interrupted turn may arrive.
func reportBarge(stale int) error {
	if stale > 0 {
		return fmt.Errorf("FAIL: %d stale audio frame(s) arrived after flush_audio", stale)
	}
	fmt.Println("barge    PASS — no stale frames after the flush")
	return nil
}
