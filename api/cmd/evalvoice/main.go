// Command evalvoice scores the recorded shop clips against the expected slots.
//
// It is the Phase 0 measurement, not a product path: it transcribes each WAV
// with Sarvam, checks the names and numbers the owner actually said, and runs
// the confirmation clips through the Decisions gate. The output is a pass/fail
// report and a transcript corpus that later work is tuned against.
//
//	make evalvoice
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"vocalflow/api/internal/ai"
	"vocalflow/api/internal/audio"
	"vocalflow/api/internal/envfile"
	"vocalflow/api/internal/stt"
)

type Line struct {
	ID       string         `json:"id"`
	Category string         `json:"category"`
	Text     string         `json:"text"`
	Expect   map[string]any `json:"expect"`
}

type GateResult struct {
	Prompt     string  `json:"prompt"`
	Expected   string  `json:"expected"`
	Outcome    string  `json:"outcome"`
	Confidence float64 `json:"confidence"`
	Pass       bool    `json:"pass"`
}

type ClipResult struct {
	ID         string      `json:"id"`
	Category   string      `json:"category"`
	File       string      `json:"file"`
	SHA256     string      `json:"sha256"`
	DurationMS int64       `json:"duration_ms"`
	Transcript string      `json:"transcript"`
	Language   string      `json:"language"`
	STTMS      int64       `json:"stt_ms"`
	Error      string      `json:"error,omitempty"`
	Score      Score       `json:"score"`
	Gate       *GateResult `json:"gate,omitempty"`
	Pass       bool        `json:"pass"`
}

type Report struct {
	GeneratedAt string       `json:"generated_at"`
	Model       string       `json:"stt_model"`
	Clips       []ClipResult `json:"clips"`
	Summary     Summary      `json:"summary"`
}

type Summary struct {
	Clips        int     `json:"clips"`
	Transcripts  int     `json:"transcripts"`
	NamesHit     int     `json:"names_hit"`
	NamesTotal   int     `json:"names_total"`
	NumbersHit   int     `json:"numbers_hit"`
	NumbersTotal int     `json:"numbers_total"`
	GatePass     int     `json:"gate_pass"`
	GateTotal    int     `json:"gate_total"`
	STTMinMS     int64   `json:"stt_min_ms"`
	STTMedianMS  int64   `json:"stt_median_ms"`
	STTP90MS     int64   `json:"stt_p90_ms"`
	STTMaxMS     int64   `json:"stt_max_ms"`
	Verdict      string  `json:"verdict"`
	NamesPct     float64 `json:"names_pct"`
	NumbersPct   float64 `json:"numbers_pct"`
}

// The confirmation prompt is fixed: all three confirmation clips are answers to
// the same question, which is how the gate sees them in a real turn.
const gatePrompt = "Shyam ka ₹600 ka bill confirm karein?"

func main() {
	envfile.Load(".env", "../.env", "../../.env")

	clipsDir := flag.String("clips", "../eval", "directory holding dictation.json and the WAV files")
	out := flag.String("out", "../eval/report.json", "where to write the report")
	doGate := flag.Bool("gate", true, "run confirmation clips through the Decisions gate")
	strict := flag.Bool("strict", false, "exit non-zero when a gate fails")
	flag.Parse()

	if err := run(*clipsDir, *out, *doGate, *strict); err != nil {
		fmt.Fprintln(os.Stderr, "evalvoice:", err)
		os.Exit(1)
	}
}

func run(clipsDir, outPath string, doGate, strict bool) error {
	dictation, err := os.ReadFile(filepath.Join(clipsDir, "dictation.json"))
	if err != nil {
		return fmt.Errorf("read dictation.json: %w", err)
	}
	var lines []Line
	if err := json.Unmarshal(dictation, &lines); err != nil {
		return fmt.Errorf("parse dictation.json: %w", err)
	}
	if len(lines) == 0 {
		return fmt.Errorf("dictation.json is empty")
	}

	key := os.Getenv("SARVAM_API_KEY")
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("SARVAM_API_KEY is not set")
	}
	sar := stt.NewSarvam(key, os.Getenv("SARVAM_MODEL"))
	defer sar.Close()

	var gate *ai.Decisions
	if doGate && ai.NewDecisionsFromEnv().Available() {
		gate = ai.NewDecisionsFromEnv()
	}
	if doGate && gate == nil {
		fmt.Println("note: DECISION_API_KEY is not set; confirmation clips are transcribed but not gated")
	}

	report := Report{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Model:       sarvamModelName(),
	}
	latencies := make([]int64, 0, len(lines))

	rows := make([]string, 0, len(lines))
	for _, line := range lines {
		res := ClipResult{ID: line.ID, Category: line.Category, File: line.ID + ".wav"}

		path := filepath.Join(clipsDir, res.File)
		pcm, rate, err := audio.ReadPCM16(path)
		if err != nil {
			res.Error = err.Error()
			report.Clips = append(report.Clips, res)
			rows = append(rows, fmtRow(res))
			continue
		}
		res.DurationMS = audio.Duration(pcm, rate).Milliseconds()
		if raw, err := os.ReadFile(path); err == nil {
			sum := sha256.Sum256(raw)
			res.SHA256 = hex.EncodeToString(sum[:])
		}

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		started := time.Now()
		tr, err := sar.Transcribe(ctx, stt.Request{
			PCM:        pcm,
			SampleRate: rate,
			Language:   stt.LanguageHinglish,
		})
		res.STTMS = time.Since(started).Milliseconds()
		cancel()

		if err != nil {
			res.Error = err.Error()
			report.Clips = append(report.Clips, res)
			rows = append(rows, fmtRow(res))
			continue
		}
		latencies = append(latencies, res.STTMS)
		res.Transcript = tr.Text
		res.Language = tr.Language
		res.Score = scoreClip(tr.Text, line.Expect)

		res.Pass = res.Score.AllHit()

		if line.Category == "confirm" && gate != nil {
			expected, _ := line.Expect["decision"].(string)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			dec, _, gateErr := gate.Ask(ctx, ai.GateInput{
				Kind:      ai.GateConfirm,
				Prompt:    gatePrompt,
				Draft:     "bill · customer Shyam · 1 line(s) · ₹600",
				Utterance: tr.Text,
			})
			cancel()
			if gateErr != nil {
				res.Gate = &GateResult{Prompt: gatePrompt, Expected: expected, Outcome: "error: " + gateErr.Error()}
			} else {
				got := string(dec.Outcome)
				res.Gate = &GateResult{
					Prompt:     gatePrompt,
					Expected:   expected,
					Outcome:    got,
					Confidence: dec.Confidence,
					Pass:       got == expectedOutcome(expected),
				}
			}
			res.Pass = res.Pass && res.Gate.Pass
		}

		report.Clips = append(report.Clips, res)
		rows = append(rows, fmtRow(res))
	}

	report.Summary = summarise(report.Clips, latencies)

	fmt.Printf("%-10s %-6s %-7s %-7s %-6s %-5s %s\n", "id", "dur", "stt", "names", "nums", "conf", "transcript")
	for _, row := range rows {
		fmt.Println(row)
	}
	fmt.Println()
	printSummary(report.Summary)

	if err := os.WriteFile(outPath, mustJSON(report), 0o644); err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	manifestPath := filepath.Join(clipsDir, "manifest.json")
	if err := os.WriteFile(manifestPath, mustJSON(buildManifest(report)), 0o644); err != nil {
		return fmt.Errorf("write manifest: %w", err)
	}
	fmt.Printf("\nreport:   %s\nmanifest: %s\n", outPath, manifestPath)

	if strict && report.Summary.Verdict != "PASS" {
		return fmt.Errorf("gates failed: %s", report.Summary.Verdict)
	}
	return nil
}

func fmtRow(r ClipResult) string {
	if r.Error != "" {
		return fmt.Sprintf("%-10s %-6s %-7s %-7s %-6s %-5s %s",
			r.ID, ms(r.DurationMS), "-", "-", "-", "-", "ERROR "+truncate(r.Error, 60))
	}
	names := fmt.Sprintf("%d/%d", r.Score.NamesHit, r.Score.NamesTotal)
	nums := fmt.Sprintf("%d/%d", r.Score.NumbersHit, r.Score.NumbersTotal)
	conf := ""
	if r.Gate != nil {
		conf = "fail"
		if r.Gate.Pass {
			conf = "ok"
		}
	}
	return fmt.Sprintf("%-10s %-6s %-7s %-7s %-6s %-5s %s",
		r.ID, ms(r.DurationMS), ms(r.STTMS), names, nums, conf, truncate(r.Transcript, 70))
}

func summarise(clips []ClipResult, latencies []int64) Summary {
	s := Summary{Clips: len(clips)}
	for _, c := range clips {
		if c.Error == "" {
			s.Transcripts++
		}
		s.NamesHit += c.Score.NamesHit
		s.NamesTotal += c.Score.NamesTotal
		s.NumbersHit += c.Score.NumbersHit
		s.NumbersTotal += c.Score.NumbersTotal
		if c.Gate != nil {
			s.GateTotal++
			if c.Gate.Pass {
				s.GatePass++
			}
		}
	}
	if len(latencies) > 0 {
		sorted := append([]int64(nil), latencies...)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
		s.STTMinMS = sorted[0]
		s.STTMedianMS = sorted[len(sorted)/2]
		idx := len(sorted) * 9 / 10
		if idx >= len(sorted) {
			idx = len(sorted) - 1
		}
		s.STTP90MS = sorted[idx]
		s.STTMaxMS = sorted[len(sorted)-1]
	}
	if s.NamesTotal > 0 {
		s.NamesPct = float64(s.NamesHit) / float64(s.NamesTotal) * 100
	}
	if s.NumbersTotal > 0 {
		s.NumbersPct = float64(s.NumbersHit) / float64(s.NumbersTotal) * 100
	}

	var fails []string
	if s.Transcripts < s.Clips {
		fails = append(fails, fmt.Sprintf("%d/%d clips transcribed", s.Transcripts, s.Clips))
	}
	if s.NamesPct < 90 {
		fails = append(fails, fmt.Sprintf("names %.0f%% < 90%%", s.NamesPct))
	}
	if s.NumbersTotal > 0 && s.NumbersHit < s.NumbersTotal {
		fails = append(fails, fmt.Sprintf("numbers %d/%d (must be 100%%)", s.NumbersHit, s.NumbersTotal))
	}
	if s.GateTotal > 0 && s.GatePass < s.GateTotal {
		fails = append(fails, fmt.Sprintf("gate %d/%d", s.GatePass, s.GateTotal))
	}
	if s.STTMedianMS > 800 {
		fails = append(fails, fmt.Sprintf("median stt %dms > 800ms", s.STTMedianMS))
	}
	if len(fails) == 0 {
		s.Verdict = "PASS"
	} else {
		s.Verdict = "FAIL — " + strings.Join(fails, "; ")
	}
	return s
}

func printSummary(s Summary) {
	fmt.Printf("clips        %d transcribed %d/%d\n", s.Clips, s.Transcripts, s.Clips)
	fmt.Printf("names        %d/%d (%.0f%%)  gate >= 90%%\n", s.NamesHit, s.NamesTotal, s.NamesPct)
	fmt.Printf("numbers      %d/%d (%.0f%%)  gate = 100%%\n", s.NumbersHit, s.NumbersTotal, s.NumbersPct)
	if s.GateTotal > 0 {
		fmt.Printf("confirmation %d/%d correct\n", s.GatePass, s.GateTotal)
	}
	fmt.Printf("stt latency  %dms / %dms / %dms / %dms (min/median/p90/max)\n", s.STTMinMS, s.STTMedianMS, s.STTP90MS, s.STTMaxMS)
	fmt.Printf("verdict      %s\n", s.Verdict)
}

// expectedOutcome maps the corpus vocabulary ("accept") onto the gate's
// vocabulary ("commit"). The corpus stays in the language a person would use.
func expectedOutcome(decision string) string {
	switch decision {
	case "accept":
		return string(ai.OutcomeCommit)
	case "reject":
		return string(ai.OutcomeReject)
	case "modify":
		return string(ai.OutcomeModify)
	case "unrelated":
		return string(ai.OutcomeUnrelated)
	default:
		return decision
	}
}

// ManifestEntry is the committable record of a clip: enough to prove the audio
// that produced the report, without committing the audio itself.
type ManifestEntry struct {
	ID         string `json:"id"`
	File       string `json:"file"`
	Category   string `json:"category"`
	SHA256     string `json:"sha256"`
	DurationMS int64  `json:"duration_ms"`
	Bytes      int64  `json:"bytes,omitempty"`
}

type Manifest struct {
	Version     int             `json:"version"`
	GeneratedAt string          `json:"generated_at"`
	SampleRate  int             `json:"sample_rate"`
	Count       int             `json:"count"`
	Clips       []ManifestEntry `json:"clips"`
}

func buildManifest(r Report) Manifest {
	m := Manifest{Version: 1, GeneratedAt: r.GeneratedAt, SampleRate: 16000}
	for _, c := range r.Clips {
		if c.Error != "" {
			continue
		}
		m.Clips = append(m.Clips, ManifestEntry{
			ID: c.ID, File: c.File, Category: c.Category,
			SHA256: c.SHA256, DurationMS: c.DurationMS,
		})
	}
	m.Count = len(m.Clips)
	return m
}

func sarvamModelName() string {
	if v := strings.TrimSpace(os.Getenv("SARVAM_MODEL")); v != "" {
		return v
	}
	return stt.DefaultSarvamModel
}

func mustJSON(v any) []byte {
	out, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return []byte("{}")
	}
	return append(out, '\n')
}

func ms(v int64) string {
	if v <= 0 {
		return "-"
	}
	if v < 1000 {
		return fmt.Sprintf("%dms", v)
	}
	return fmt.Sprintf("%.1fs", float64(v)/1000)
}

func truncate(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
