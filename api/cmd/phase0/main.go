// Command phase0 is the Phase 0 verification harness for the conversational
// voice build. It exists so the risky parts of the architecture can be proven
// before any of it is wired into the product:
//
//	phase0 decisions   - ask the Gemini Decisions gate one question and show the raw answer
//	phase0 embeddings  - embed two strings and report cosine similarity
//	phase0 echo        - replay a barge-in against the turn manager and verify the race rules
//	phase0 stt         - transcribe a WAV file with the configured provider
//	phase0 selfcheck   - run everything that is unblocked
//
// Nothing here touches the accounting core or the existing voice path. It is a
// measuring instrument, not a feature.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"vocalflow/api/internal/ai"
	"vocalflow/api/internal/audio"
	"vocalflow/api/internal/envfile"
	"vocalflow/api/internal/stt"
	"vocalflow/api/internal/tts"
	"vocalflow/api/internal/voice"
)

func main() {
	envfile.Load(".env", "../.env", "../../.env")

	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	var err error
	switch os.Args[1] {
	case "decisions":
		err = runDecisions(os.Args[2:])
	case "embeddings":
		err = runEmbeddings(os.Args[2:])
	case "echo":
		err = runEcho(os.Args[2:])
	case "stt":
		err = runSTT(os.Args[2:])
	case "sarvam-stt":
		err = runSarvamSTT(os.Args[2:])
	case "sarvam-tts":
		err = runSarvamTTS(os.Args[2:])
	case "converse":
		err = runConverse(os.Args[2:])
	case "selfcheck":
		err = runSelfCheck(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "phase0:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `phase0 — conversational voice Phase 0 harness

  phase0 decisions -kind confirm|destructive|entity \
                   -utterance "haan kar do" \
                   -prompt "Shyam ka ₹600 ka bill confirm karein?" \
                   -draft "bill · customer Shyam · 1 line(s)" \
                   -candidates "Shyam,Sham"

  phase0 embeddings -a "Shyam ko 15 din ka udhaar dete hain" -b "Shyam udhaar"

  phase0 echo

  phase0 stt -file clip.wav [-lang hinglish]
  phase0 sarvam-stt -file clip.wav [-manual] [-realtime] [-keyterms "gehu,chawal"]
  phase0 sarvam-tts -text "नमस्ते, बिल तैयार है" [-speaker simran_en_customer] [-reuse]
  phase0 converse [-file clip.wav] [-barge 2s] [-barge-in]
  phase0 selfcheck

Environment (loaded from .env if present):
  DECISION_API_KEY                    Decisions gate (dedicated; no fallback)
  DECISION_API_URL                    endpoint override (REST path may differ by API version)
  EMBEDDING_API_KEY                   Tier 2 memory embeddings (no fallback key)
  EMBEDDING_MODEL                     default gemini-embedding-001
  SARVAM_API_KEY                       speech in
  SARVAM_MODEL                         default saaras:v4
`)
}

// ---------------------------------------------------------------- decisions

func runDecisions(args []string) error {
	fs := flag.NewFlagSet("decisions", flag.ContinueOnError)
	kind := fs.String("kind", "confirm", "confirm | destructive | entity")
	utterance := fs.String("utterance", "haan kar do", "what the shop owner said")
	prompt := fs.String("prompt", "Shyam ka ₹600 ka bill confirm karein?", "the exact sentence the assistant spoke")
	draft := fs.String("draft", "bill · customer Shyam · 1 line(s) · 20 packet biscuits @ ₹30.00", "compact draft summary")
	candidates := fs.String("candidates", "", "comma-separated names for -kind entity")
	repeat := fs.Int("repeat", 1, "run the same question N times to see stability")
	if err := fs.Parse(args); err != nil {
		return err
	}

	client := ai.NewDecisionsFromEnv()
	if !client.Available() {
		return fmt.Errorf("DECISION_API_KEY is not set")
	}

	in := ai.GateInput{
		Kind:      ai.GateKind(*kind),
		Prompt:    *prompt,
		Draft:     *draft,
		Utterance: *utterance,
	}
	if *candidates != "" {
		for _, c := range strings.Split(*candidates, ",") {
			if c = strings.TrimSpace(c); c != "" {
				in.Candidates = append(in.Candidates, c)
			}
		}
	}

	fmt.Printf("model   %s\n", ai.DefaultDecisionModel)
	fmt.Printf("kind    %s\n", in.Kind)
	fmt.Printf("prompt  %s\n", in.Prompt)
	fmt.Printf("said    %q\n\n", in.Utterance)

	for i := 0; i < *repeat; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		started := time.Now()
		dec, raw, err := client.Ask(ctx, in)
		elapsed := time.Since(started)
		cancel()
		if err != nil {
			return fmt.Errorf("%w%s", err, authHint(err))
		}

		fmt.Printf("run %d  %s\n", i+1, elapsed.Round(time.Millisecond))
		if pretty, err := json.MarshalIndent(json.RawMessage(raw), "", "  "); err == nil {
			fmt.Printf("raw:\n%s\n", pretty)
		}
		fmt.Printf("outcome     %s\n", dec.Outcome)
		if dec.Entity != "" {
			fmt.Printf("entity      %s\n", dec.Entity)
		}
		fmt.Printf("confidence  %.3f\n", dec.Confidence)
		fmt.Printf("probs       %s\n\n", ai.SortedProbs(dec.Probs))
	}
	return nil
}

// authHint turns the API's most common failure into an instruction, because a
// bare 403 during Phase 0 is otherwise indistinguishable from a wrong endpoint.
func authHint(err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "status 403"), strings.Contains(msg, "ACCESS_DENIED"):
		return "\n\nhint: the key is present but the project cannot use the Generative Language API " +
			"for this model. Enable the API (and the Decisions model) for the key's project in " +
			"Google AI Studio / Cloud console, or issue a fresh key. The endpoint and request " +
			"shape have already been verified against the SDK, so this is an access problem, not a bug."
	case strings.Contains(msg, "status 404"):
		return "\n\nhint: 404 means the endpoint path or model name is not served for this key's " +
			"API version. Override with DECISION_API_URL / DECISION_MODEL for a quick test."
	case strings.Contains(msg, "status 401"), strings.Contains(msg, "API key not valid"):
		return "\n\nhint: the key was rejected. Check DECISION_API_KEY."
	}
	return ""
}

// --------------------------------------------------------------- embeddings

func runEmbeddings(args []string) error {
	fs := flag.NewFlagSet("embeddings", flag.ContinueOnError)
	a := fs.String("a", "Shyam ko hamesha 15 din ka udhaar dete hain", "first text")
	b := fs.String("b", "Shyam udhaar 15 din", "second text")
	c := fs.String("c", "Gehu ka rate 40 rupaye kilo hai", "unrelated text, for contrast")
	if err := fs.Parse(args); err != nil {
		return err
	}

	client := ai.NewEmbeddingsFromEnv()
	if !client.Available() {
		return fmt.Errorf("EMBEDDING_API_KEY is not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	started := time.Now()
	va, err := client.Embed(ctx, *a)
	if err != nil {
		return fmt.Errorf("%w%s", err, authHint(err))
	}
	vb, err := client.Embed(ctx, *b)
	if err != nil {
		return fmt.Errorf("%w%s", err, authHint(err))
	}
	vc, err := client.Embed(ctx, *c)
	if err != nil {
		return fmt.Errorf("%w%s", err, authHint(err))
	}
	elapsed := time.Since(started)

	fmt.Printf("model  %s\n", client.Model())
	fmt.Printf("dim    %d\n", len(va))
	fmt.Printf("3 calls in %s\n\n", elapsed.Round(time.Millisecond))
	fmt.Printf("cosine(related)   %.4f\n", ai.Cosine(va, vb))
	fmt.Printf("cosine(unrelated) %.4f\n", ai.Cosine(va, vc))
	if ai.Cosine(va, vb) <= ai.Cosine(va, vc) {
		fmt.Println("\nWARN: the related pair did not score above the unrelated pair; retrieval would be noisy")
	}
	return nil
}

// --------------------------------------------------------------------- echo

// runEcho exercises the barge-in rules with no network at all. It is the check
// that stops two turns from writing the same draft.
func runEcho(args []string) error {
	fs := flag.NewFlagSet("echo", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}

	ctx := context.Background()
	store := voice.NewMemStore()
	mgr := voice.NewManager(store)

	fail := func(format string, a ...any) error {
		return fmt.Errorf(format, a...)
	}

	// Turn 1 starts a bill and adds a line.
	t1, _, err := mgr.Begin(ctx, "phase0")
	if err != nil {
		return err
	}
	if err := mgr.Apply(t1, func(st *voice.State) error {
		st.Draft.Kind = "bill"
		st.Draft.CustomerName = "Shyam"
		st.Draft.Lines = append(st.Draft.Lines, voice.DraftLine{
			ItemName: "biscuits", Qty: "20", Unit: "packet", AmountMode: "rate", RatePaise: 3000,
		})
		return nil
	}); err != nil {
		return err
	}
	fmt.Println("turn 1  added 20 packet biscuits to the draft")

	// The owner starts speaking again: this is the barge-in.
	t2, st2, err := mgr.Begin(ctx, "phase0")
	if err != nil {
		return err
	}
	fmt.Printf("turn 2  claimed the session (seq %d); inherited %d line(s)\n", t2.Seq(), len(st2.Draft.Lines))

	// Turn 1's model call finishes after the interruption and tries to write.
	err = mgr.Apply(t1, func(st *voice.State) error {
		st.Draft.Lines = append(st.Draft.Lines, voice.DraftLine{ItemName: "chawal", Qty: "5", Unit: "kg"})
		return nil
	})
	if err == nil {
		return fail("stale turn was allowed to write")
	}
	if err != voice.ErrStaleTurn {
		return fail("stale turn returned %v, want ErrStaleTurn", err)
	}
	fmt.Println("turn 1  rejected (stale) — its late write did not land")

	// Turn 1's late cleanup must be a no-op: turn 2's Begin already restored the
	// base, so there is nothing left to undo and nothing to overwrite.
	if err := mgr.Rollback(t1); err != nil {
		return fail("late rollback should be a no-op, got %v", err)
	}
	settled, _ := store.Peek("phase0")
	if len(settled.Draft.Lines) != 0 {
		return fail("late rollback touched the draft: %d lines", len(settled.Draft.Lines))
	}
	fmt.Println("turn 1  late rollback was a no-op — turn 2 already restored the base")

	// Turn 2 completes normally.
	if err := mgr.Apply(t2, func(st *voice.State) error {
		st.Draft.Lines = append(st.Draft.Lines, voice.DraftLine{ItemName: "chawal", Qty: "5", Unit: "kg"})
		return nil
	}); err != nil {
		return err
	}
	if err := mgr.Settle(t2); err != nil {
		return err
	}
	final, _ := store.Peek("phase0")
	fmt.Printf("turn 2  settled the draft: %s\n", final.Draft.LinesSummary())
	if len(final.Draft.Lines) != 1 {
		return fail("expected turn 2's single line, got %d", len(final.Draft.Lines))
	}

	// A clean rollback path: turn 3 mutates, then rolls back.
	t3, _, err := mgr.Begin(ctx, "phase0")
	if err != nil {
		return err
	}
	if err := mgr.Apply(t3, func(st *voice.State) error {
		st.Draft.Lines = append(st.Draft.Lines, voice.DraftLine{ItemName: "wrong", Qty: "1"})
		return nil
	}); err != nil {
		return err
	}
	if err := mgr.Rollback(t3); err != nil {
		return err
	}
	after, _ := store.Peek("phase0")
	if len(after.Draft.Lines) != 1 {
		return fail("rollback did not restore: %d lines", len(after.Draft.Lines))
	}
	fmt.Println("turn 3  rollback restored the previous draft exactly")

	// Echo gate sanity, using the same rules the gateway will apply.
	speaker := voice.NewSpeaker(voice.DefaultTail)
	base := time.Now()
	speaker.Queue(base.Add(2 * time.Second))
	if !speaker.DropMic() {
		return fail("echo gate did not mute the mic during playback")
	}
	fmt.Println("echo    mic muted while the bot speaks; tail covers the ring-out")

	fmt.Println("\nPASS  turn_seq, stale-write rejection and rollback all behave")
	return nil
}

// ---------------------------------------------------------------------- stt

func runSTT(args []string) error {
	fs := flag.NewFlagSet("stt", flag.ContinueOnError)
	file := fs.String("file", "", "path to a 16-bit PCM WAV file")
	lang := fs.String("lang", "hinglish", "en | hi | hinglish")
	provider := fs.String("provider", "sarvam", "sarvam (the only speech provider)")
	keyterms := fs.Bool("keyterms", true, "send shop keyterms")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *file == "" {
		return fmt.Errorf("-file is required")
	}

	pcm, rate, err := audio.ReadPCM16(*file)
	if err != nil {
		return err
	}

	tr, name, err := buildTranscriber(*provider)
	if err != nil {
		return err
	}
	defer tr.Close()

	req := stt.Request{
		PCM:        pcm,
		SampleRate: rate,
		Language:   stt.NormalizeLanguage(*lang),
	}
	if *keyterms {
		req.Keyterms = []string{
			"stock", "bill", "customer", "grahak", "jama", "baaki",
			"gehu", "chawal", "cheeni", "atta", "dal", "tel", "namak",
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	fmt.Printf("provider  %s\n", name)
	fmt.Printf("file      %s (%.2fs @ %dHz)\n", filepath.Base(*file), float64(len(pcm))/float64(rate), rate)

	started := time.Now()
	res, err := tr.Transcribe(ctx, req)
	elapsed := time.Since(started)
	if err != nil {
		return err
	}

	fmt.Printf("latency   %s\n", elapsed.Round(time.Millisecond))
	fmt.Printf("language  %s\n", res.Language)
	fmt.Printf("text      %s\n", res.Text)
	return nil
}

func buildTranscriber(override string) (stt.Transcriber, string, error) {
	provider := strings.ToLower(strings.TrimSpace(override))
	if provider == "" || provider == "auto" {
		provider = "sarvam"
	}
	if provider != "sarvam" {
		return nil, "", fmt.Errorf("unknown provider %q; sarvam is the only speech provider", provider)
	}
	key := os.Getenv("SARVAM_API_KEY")
	if key == "" {
		return nil, "", fmt.Errorf("SARVAM_API_KEY is not set")
	}
	return stt.NewSarvam(key, os.Getenv("SARVAM_MODEL")), "sarvam", nil
}

// -------------------------------------------------------------- sarvam live

// runSarvamSTT streams a WAV through the realtime socket. It is the Phase 0
// proof that the streaming contract works before the audio gateway depends on it.
func runSarvamSTT(args []string) error {
	fs := flag.NewFlagSet("sarvam-stt", flag.ContinueOnError)
	file := fs.String("file", "", "path to a 16-bit PCM WAV file")
	manual := fs.Bool("manual", false, "delimit the turn from the client (speech_start/speech_end/flush)")
	realtime := fs.Bool("realtime", false, "pace audio at 100 ms per chunk instead of sending it as fast as possible")
	keyterms := fs.String("keyterms", "gehu,chawal,cheeni,atta,dal,tel,sabun,biscuit,Shyam,Ramesh", "comma-separated shop vocabulary")
	silence := fs.Int("silence", 500, "end-of-turn silence in ms (vad mode)")
	threshold := fs.Float64("threshold", 0.3, "VAD activation threshold")
	verbose := fs.Bool("v", false, "print every server event")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *file == "" {
		return fmt.Errorf("-file is required")
	}

	key := os.Getenv("SARVAM_API_KEY")
	if key == "" {
		return fmt.Errorf("SARVAM_API_KEY is not set")
	}

	pcm, rate, err := audio.ReadPCM16(*file)
	if err != nil {
		return err
	}
	if rate != 16000 {
		return fmt.Errorf("%s is %dHz; the realtime socket expects 16000", *file, rate)
	}

	cfg := stt.SarvamLiveConfig{
		SilenceMS: *silence,
		Threshold: *threshold,
	}
	if *manual {
		cfg.Endpointing = "manual"
	}
	live := stt.NewSarvamLive(key, os.Getenv("SARVAM_MODEL"), cfg)
	defer live.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	sess, err := live.DialLive(ctx, stt.Request{
		Language: stt.LanguageHinglish,
		Keyterms: splitCSV(*keyterms),
	})
	if err != nil {
		return fmt.Errorf("%w%s", err, authHint(err))
	}
	defer sess.Close()

	if *verbose {
		if tap, ok := sess.(interface{ OnEvent(func([]byte)) }); ok {
			tap.OnEvent(func(raw []byte) {
				fmt.Printf("event    %s\n", clip(string(raw), 220))
			})
		}
	}

	var partials int
	sess.OnInterim(func(text string) {
		partials++
		if partials <= 3 {
			fmt.Printf("partial  %s\n", text)
		}
	})
	if sig, ok := sess.(stt.SpeechSignal); ok {
		sig.OnSpeech(func(start bool) {
			if start {
				fmt.Println("vad      speech_start")
			} else {
				fmt.Println("vad      speech_end")
			}
		})
	}
	if starter, ok := sess.(stt.ManualTurn); ok {
		if err := starter.StartUtterance(); err != nil {
			return err
		}
	}

	const chunkSamples = 1600 // 100 ms at 16 kHz
	started := time.Now()
	for off := 0; off < len(pcm); off += chunkSamples {
		end := off + chunkSamples
		if end > len(pcm) {
			end = len(pcm)
		}
		if err := sess.WritePCM(pcm[off:end]); err != nil {
			return err
		}
		if *realtime {
			time.Sleep(100 * time.Millisecond)
		}
	}
	sent := time.Since(started)

	finishStart := time.Now()
	res, err := sess.Finish()
	finishMs := time.Since(finishStart)
	if err != nil {
		return fmt.Errorf("%w%s", err, authHint(err))
	}

	fmt.Printf("\nsent     %.2fs of audio in %s\n", float64(len(pcm))/16000, sent.Round(time.Millisecond))
	fmt.Printf("final    %s\n", res.Text)
	fmt.Printf("language %s (confidence %.2f)\n", res.Language, res.Confidence)
	fmt.Printf("latency  %s to final, %d partial(s)\n", finishMs.Round(time.Millisecond), partials)
	return nil
}

// runSarvamTTS synthesizes a sentence and measures first-audio latency. With
// -reuse it sends a second sentence on the same socket, which is the flush-and-
// reuse behaviour the gateway depends on.
func runSarvamTTS(args []string) error {
	fs := flag.NewFlagSet("sarvam-tts", flag.ContinueOnError)
	text := fs.String("text", "नमस्ते, आपका बिल तैयार है।", "text to synthesize")
	speaker := fs.String("speaker", tts.DefaultSpeaker, "v4-flash persona id")
	lang := fs.String("lang", "hi-IN", "hi-IN | en-IN")
	rate := fs.Int("rate", 16000, "sample rate")
	reuse := fs.Bool("reuse", false, "send a second sentence on the same socket")
	save := fs.String("save", "", "write the audio to this WAV path")
	if err := fs.Parse(args); err != nil {
		return err
	}

	key := os.Getenv("SARVAM_API_KEY")
	if key == "" {
		return fmt.Errorf("SARVAM_API_KEY is not set")
	}

	client := tts.NewClient(key, os.Getenv("SARVAM_TTS_MODEL"))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	dialStart := time.Now()
	sess, err := client.Dial(ctx, tts.Options{Language: *lang, Speaker: *speaker, SampleRate: *rate, Preprocessing: true})
	if err != nil {
		return err
	}
	defer sess.Close()
	dialMs := time.Since(dialStart)

	var (
		firstAt time.Time
		bytes   int
		pcm     []int16
		lock    sync.Mutex
	)

	sess.OnAudio(func(c tts.Chunk) {
		lock.Lock()
		if firstAt.IsZero() {
			firstAt = time.Now()
		}
		bytes += len(c.Data)
		for i := 0; i+1 < len(c.Data); i += 2 {
			pcm = append(pcm, int16(c.Data[i])|int16(c.Data[i+1])<<8)
		}
		lock.Unlock()
	})

	fmt.Printf("model    %s\n", client.Model())
	fmt.Printf("speaker  %s (%s @ %dHz)\n", *speaker, *lang, *rate)
	fmt.Printf("dial     %s\n", dialMs.Round(time.Millisecond))

	runOne := func(label, sentence string) error {
		lock.Lock()
		firstAt = time.Time{}
		bytes = 0
		lock.Unlock()

		sent := time.Now()
		if err := sess.SendText(sentence); err != nil {
			return err
		}
		if err := sess.Flush(); err != nil {
			return err
		}
		if err := sess.WaitFinal(ctx, 30*time.Second); err != nil {
			return err
		}

		lock.Lock()
		first := time.Duration(0)
		if !firstAt.IsZero() {
			first = firstAt.Sub(sent)
		}
		n := bytes
		lock.Unlock()

		audioSeconds := float64(n) / float64(*rate*2)
		fmt.Printf("%s  first audio %s · %d bytes · %.2fs of speech\n",
			label, first.Round(time.Millisecond), n, audioSeconds)
		return nil
	}

	if err := runOne("first   ", *text); err != nil {
		return err
	}
	if *reuse {
		if err := runOne("reuse   ", "ठीक है, अगला आइटम बोलिए।"); err != nil {
			return err
		}
	}

	if *save != "" {
		lock.Lock()
		out := append([]int16(nil), pcm...)
		lock.Unlock()
		if err := audio.WritePCM16WAV(*save, out, *rate); err != nil {
			return err
		}
		fmt.Printf("saved    %s\n", *save)
	}
	return nil
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func splitCSV(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// ---------------------------------------------------------------- selfcheck

func runSelfCheck(args []string) error {
	fs := flag.NewFlagSet("selfcheck", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}

	fmt.Println("== turn manager / barge-in ==")
	if err := runEcho(nil); err != nil {
		return err
	}

	fmt.Println("\n== decisions gate ==")
	if ai.NewDecisionsFromEnv().Available() {
		if err := runDecisions([]string{"-repeat", "1"}); err != nil {
			return err
		}
	} else {
		fmt.Println("SKIP  DECISION_API_KEY is not set")
	}

	fmt.Println("\n== embeddings ==")
	if ai.NewEmbeddingsFromEnv().Available() {
		if err := runEmbeddings(nil); err != nil {
			return err
		}
	} else {
		fmt.Println("SKIP  EMBEDDING_API_KEY is not set")
	}

	fmt.Println("\n== sarvam streaming ==")
	if os.Getenv("SARVAM_API_KEY") == "" {
		fmt.Println("SKIP  SARVAM_API_KEY not set")
		return nil
	}
	fmt.Println("run: phase0 sarvam-stt -file <clip.wav> -manual")
	fmt.Println("run: phase0 sarvam-tts -reuse")
	return nil
}
