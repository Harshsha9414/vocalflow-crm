package stt

import (
	"encoding/json"
	"testing"
)

// The wire sometimes sends `language_confidence` as a number and sometimes as a
// string. A strict string field makes json.Unmarshal fail, and because the read
// pump skips undecodable frames it silently dropped the final transcript. This
// test pins the tolerant decoding.
func TestSarvamEventAcceptsBothConfidenceShapes(t *testing.T) {
	cases := []string{
		`{"event":"transcript.final","utterance_idx":0,"text":"1.5 kilo gehu","language":"hi-IN","language_confidence":1.0}`,
		`{"event":"transcript.final","utterance_idx":0,"text":"1.5 kilo gehu","language":"hi-IN","language_confidence":"0.97"}`,
		`{"event":"transcript.final","utterance_idx":0,"text":"1.5 kilo gehu","language":"hi-IN"}`,
	}
	for _, raw := range cases {
		var ev sarvamEvent
		if err := json.Unmarshal([]byte(raw), &ev); err != nil {
			t.Fatalf("unmarshal failed for %s: %v", raw, err)
		}
		if ev.Event != "transcript.final" || ev.Text != "1.5 kilo gehu" {
			t.Fatalf("event lost its payload: %+v", ev)
		}
	}
}

func TestSarvamEventToleratesUnknownConfidenceShape(t *testing.T) {
	var ev sarvamEvent
	raw := `{"event":"transcript.final","text":"haan","language_confidence":{"odd":true}}`
	if err := json.Unmarshal([]byte(raw), &ev); err != nil {
		t.Fatalf("an unknown confidence shape must not drop the transcript: %v", err)
	}
	if ev.Text != "haan" {
		t.Fatalf("text lost: %+v", ev)
	}
}

func TestRealtimeLanguage(t *testing.T) {
	cases := map[string]string{
		LanguageHinglish: "auto",
		LanguageHindi:    "hi-IN",
		LanguageEnglish:  "en-IN",
		"multi":          "auto",
		"":               "en-IN",
	}
	for in, want := range cases {
		if got := realtimeLanguage(in); got != want {
			t.Fatalf("realtimeLanguage(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCompactKeyterms(t *testing.T) {
	in := []string{"gehu", "Gehu", " chawal ", "", "x", "dal", "dal"}
	got := compactKeyterms(in, 50)
	want := []string{"gehu", "chawal", "dal"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}

	many := make([]string, 0, 80)
	for i := 0; i < 80; i++ {
		many = append(many, string(rune('a'+i%26))+string(rune('a'+i/26)))
	}
	if n := len(compactKeyterms(many, 50)); n != 50 {
		t.Fatalf("cap not applied: %d", n)
	}
}

func TestSarvamLiveDefaults(t *testing.T) {
	live := NewSarvamLive("k", "", SarvamLiveConfig{})
	if live.cfg.Mode != "codemix" || live.cfg.StreamType != "fast" || live.cfg.Endpointing != "vad" {
		t.Fatalf("unexpected defaults: %+v", live.cfg)
	}
	if live.cfg.SilenceMS != 500 {
		t.Fatalf("silence = %d, want 500", live.cfg.SilenceMS)
	}
	if live.model != DefaultSarvamModel {
		t.Fatalf("model = %q, want %q", live.model, DefaultSarvamModel)
	}
}
