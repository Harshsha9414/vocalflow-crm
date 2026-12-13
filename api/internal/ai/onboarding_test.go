package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestExtractOnboardingReadsFencedJSON(t *testing.T) {
	var gotPath string
	var gotSystem string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		body, _ := io.ReadAll(r.Body)
		var req chatRequest
		_ = json.Unmarshal(body, &req)
		if len(req.Messages) > 0 {
			gotSystem = req.Messages[0].Content
		}
		if req.ResponseFormat == nil || req.ResponseFormat.Type != "json_object" {
			t.Errorf("response_format not requested: %+v", req.ResponseFormat)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"` +
			"```json\\n{\\\"value\\\":\\\"Sharma Hardware\\\",\\\"confidence\\\":0.91}\\n```" +
			`"}}]}`))
	}))
	defer srv.Close()

	l := &LLM{
		apiKey:       "test-key",
		baseURL:      srv.URL,
		extractModel: "test-model",
		cloudEnabled: true,
		client:       srv.Client(),
	}
	value, conf, err := l.ExtractOnboarding(context.Background(), "company_name", "mera dukaan ka naam sharma hardware hai", "hinglish")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if value != "Sharma Hardware" || conf != 0.91 {
		t.Fatalf("value=%q conf=%v", value, conf)
	}
	if gotPath != "/chat/completions" {
		t.Fatalf("path = %q", gotPath)
	}
	if !strings.Contains(gotSystem, "Latin script") {
		t.Fatalf("name prompt missing transliteration rule: %q", gotSystem)
	}
}

func TestExtractOnboardingIndustryPromptHasIds(t *testing.T) {
	prompt, ok := onboardingPrompt("industry")
	if !ok {
		t.Fatal("industry prompt not found")
	}
	for _, id := range []string{"kirana", "hardware", "garments", "other"} {
		if !strings.Contains(prompt, id) {
			t.Errorf("industry prompt missing %q", id)
		}
	}
}

func TestExtractOnboardingRejectsUnknownStep(t *testing.T) {
	l := &LLM{apiKey: "k", cloudEnabled: true}
	if _, _, err := l.ExtractOnboarding(context.Background(), "nope", "x", "en"); err == nil {
		t.Fatal("expected unknown step error")
	}
}

func TestExtractOnboardingRequiresKey(t *testing.T) {
	l := &LLM{cloudEnabled: true}
	if _, _, err := l.ExtractOnboarding(context.Background(), "company_name", "x", "en"); err == nil {
		t.Fatal("expected unavailable error")
	}
}
