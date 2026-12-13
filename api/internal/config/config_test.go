package config

import (
	"strings"
	"testing"
)

func base() Config {
	return Config{
		SarvamAPIKey:   "sarvam",
		LLMAPIKey:      "groq",
		SarvamTTSModel: "bulbul:v4-flash",
		LLMModel:       "openai/gpt-oss-120b",
	}
}

func TestConversationFlagsDefaultOff(t *testing.T) {
	t.Setenv("VOICE_PTT", "")
	t.Setenv("VOICE_ALWAYS_LIVE", "")
	t.Setenv("WAKE_WORD", "")
	t.Setenv("LLM_STREAMING", "")
	c := Load()
	if c.VoicePTT || c.VoiceAlwaysLive || c.WakeWord || c.LLMStreaming {
		t.Fatalf("flags should default off: %+v", c)
	}

	t.Setenv("VOICE_PTT", "true")
	t.Setenv("VOICE_ALWAYS_LIVE", "true")
	t.Setenv("WAKE_WORD", "true")
	t.Setenv("LLM_STREAMING", "true")
	c = Load()
	if !c.VoicePTT || !c.VoiceAlwaysLive || !c.WakeWord || !c.LLMStreaming {
		t.Fatalf("flags should be on: %+v", c)
	}
}

func TestStreamingRequiresItsKeys(t *testing.T) {
	c := Config{}
	err := c.Validate()
	if err == nil {
		t.Fatal("expected a startup error with no keys")
	}
	for _, want := range []string{"SARVAM_API_KEY", "GROQ_API_KEY"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not name %s", err, want)
		}
	}
}

func TestStreamingPassesWithKeys(t *testing.T) {
	c := base()
	if err := c.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
}

func TestStreamingWarnsOnUnavailableModel(t *testing.T) {
	c := base()
	c.LLMModel = "llama-3.3-70b-versatile"
	warnings := c.Warnings()
	if len(warnings) == 0 || !strings.Contains(warnings[0], "gpt-oss-120b") {
		t.Fatalf("expected a model warning, got %v", warnings)
	}
}
