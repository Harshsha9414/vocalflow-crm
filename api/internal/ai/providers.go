package ai

import (
	"strings"

	"vocalflow/api/internal/config"
)

// ProviderInfo describes which implementation the system resolved for a stage,
// and whether it can actually serve a request right now.
type ProviderInfo struct {
	Name            string   `json:"name"`
	Available       bool     `json:"available"`
	Reason          string   `json:"reason,omitempty"`
	Languages       []string `json:"languages,omitempty"`
	DefaultLanguage string   `json:"default_language,omitempty"`
	Model           string   `json:"model,omitempty"`
}

type Modes struct {
	STT ProviderInfo `json:"stt"`
	TTS ProviderInfo `json:"tts"`
	LLM ProviderInfo `json:"llm"`
}

const (
	// STTSarvam is the only speech-to-text provider. Sarvam covers Indian
	// code-mixed speech, which is the product's actual input.
	STTSarvam = "sarvam"

	TTSOff     = "off"
	TTSSarvam  = "sarvam"
	TTSBrowser = "browser"

	LLMDeterministic = "deterministic"
	LLMCloud         = "cloud"
	LLMLocal         = "local"
)

var remoteLanguages = []string{"en", "hi", "hinglish"}

// Resolve never fails: an unusable stage degrades with a reason attached.
func Resolve(c config.Config) Modes {
	return Modes{
		STT: resolveSTT(c),
		TTS: resolveTTS(c),
		LLM: resolveLLM(c),
	}
}

func resolveSTT(c config.Config) ProviderInfo {
	if strings.TrimSpace(c.SarvamAPIKey) == "" {
		return ProviderInfo{
			Name:            STTSarvam,
			Available:       false,
			Reason:          "SARVAM_API_KEY is not set; voice input is disabled",
			Languages:       remoteLanguages,
			DefaultLanguage: "en",
			Model:           sarvamModel(c),
		}
	}
	return ProviderInfo{
		Name:            STTSarvam,
		Available:       true,
		Languages:       remoteLanguages,
		DefaultLanguage: "en",
		Model:           sarvamModel(c),
	}
}

// sarvamModel keeps the reported model and the requested model in step.
func sarvamModel(c config.Config) string {
	if strings.TrimSpace(c.SarvamModel) != "" {
		return c.SarvamModel
	}
	return "saaras:v4"
}

func resolveTTS(c config.Config) ProviderInfo {
	hasSarvam := strings.TrimSpace(c.SarvamAPIKey) != ""
	switch c.TTSProvider {
	case TTSOff:
		return ProviderInfo{Name: TTSOff, Available: false, Reason: "silent mode"}
	case TTSSarvam:
		if hasSarvam {
			return ProviderInfo{Name: TTSSarvam, Available: true}
		}
		return ProviderInfo{Name: TTSOff, Available: false, Reason: "SARVAM_API_KEY is not set"}
	case TTSBrowser:
		return ProviderInfo{Name: TTSBrowser, Available: true, Reason: "browser speech synthesis"}
	default: // auto
		if hasSarvam {
			return ProviderInfo{Name: TTSSarvam, Available: true}
		}
		return ProviderInfo{Name: TTSOff, Available: false, Reason: "silent mode (no key)"}
	}
}

func resolveLLM(c config.Config) ProviderInfo {
	hasKey := strings.TrimSpace(c.LLMAPIKey) != ""
	switch c.LLMProvider {
	case "off":
		return ProviderInfo{Name: LLMDeterministic, Available: true}
	case LLMCloud:
		if hasKey {
			return ProviderInfo{Name: LLMCloud, Available: true, Model: c.LLMModel}
		}
		return ProviderInfo{Name: LLMDeterministic, Available: true, Reason: "cloud key not set"}
	case LLMLocal:
		return ProviderInfo{Name: LLMLocal, Available: false, Reason: "local model loads with the local-llm profile"}
	default: // auto
		if hasKey {
			return ProviderInfo{Name: LLMCloud, Available: true, Model: c.LLMModel}
		}
		return ProviderInfo{Name: LLMDeterministic, Available: true}
	}
}

// SilentMode is true when the product must render prompts as text instead of
// speaking them.
func (m Modes) SilentMode() bool {
	return m.TTS.Name == TTSOff
}
