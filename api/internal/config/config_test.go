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

func TestVoiceAuthDefaults(t *testing.T) {
	for _, key := range []string{"VOICE_AUTH_URL", "VOICE_AUTH_API_KEY", "VOICE_AUTH_THRESHOLD", "VOICE_AUTH_TIMEOUT_MS", "VOICE_AUTH_TRUST_SECONDS"} {
		t.Setenv(key, "")
	}
	c := Load()
	if c.VoiceAuthURL != "http://localhost:8000" {
		t.Fatalf("VoiceAuthURL = %q", c.VoiceAuthURL)
	}
	if c.VoiceAuthAPIKey != "" || c.VoiceAuthThreshold != 0 || c.VoiceAuthThresholdInvalid {
		t.Fatalf("voice auth should default unset: %+v", c)
	}
	if c.VoiceAuthTimeoutMS != 6000 || c.VoiceAuthTrustSeconds != 300 {
		t.Fatalf("timeouts = %dms/%ds, want 6000ms/300s", c.VoiceAuthTimeoutMS, c.VoiceAuthTrustSeconds)
	}
	if c.Validate() == nil {
		// Validate still only requires the speech keys; voice auth is optional.
		t.Fatal("expected missing speech keys to fail validation")
	}
}

func TestVoiceAuthThresholdParsing(t *testing.T) {
	t.Setenv("VOICE_AUTH_THRESHOLD", "0.61")
	c := Load()
	if c.VoiceAuthThreshold != 0.61 || c.VoiceAuthThresholdInvalid {
		t.Fatalf("threshold = %v invalid=%v", c.VoiceAuthThreshold, c.VoiceAuthThresholdInvalid)
	}

	for _, bad := range []string{"loud", "0", "-0.5", "1.5"} {
		t.Setenv("VOICE_AUTH_THRESHOLD", bad)
		c = Load()
		if c.VoiceAuthThreshold != 0 || !c.VoiceAuthThresholdInvalid {
			t.Fatalf("threshold %q: got %v invalid=%v, want 0/invalid", bad, c.VoiceAuthThreshold, c.VoiceAuthThresholdInvalid)
		}
		found := false
		for _, w := range c.Warnings() {
			if strings.Contains(w, "VOICE_AUTH_THRESHOLD") {
				found = true
			}
		}
		if !found {
			t.Fatalf("threshold %q produced no warning: %v", bad, c.Warnings())
		}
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
