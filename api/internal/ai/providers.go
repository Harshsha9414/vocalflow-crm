package ai

import "vocalflow/api/internal/config"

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
	STTGoogle   = "google"
	STTDeepgram = "deepgram"
	STTSarvam   = "sarvam"
	STTLocal    = "parakeet"

	TTSOff     = "off"
	TTSSarvam  = "sarvam"
	TTSBrowser = "browser"

	LLMDeterministic = "deterministic"
	LLMCloud         = "cloud"
	LLMLocal         = "local"
)

var remoteLanguages = []string{"en", "hi", "hinglish"}

// Resolve applies the documented fallback chain. It never fails: an unusable
// provider degrades to the next one with a reason attached.
func Resolve(c config.Config) Modes {
	return Modes{
		STT: resolveSTT(c),
		TTS: resolveTTS(c),
		LLM: resolveLLM(c),
	}
}

func resolveSTT(c config.Config) ProviderInfo {
	hasDeepgram := c.DeepgramAPIKey != ""
	hasSarvam := c.SarvamAPIKey != ""

	hasGoogle := c.GoogleSTTAPIKey != ""
	switch c.STTProvider {
	case STTGoogle:
		if hasGoogle {
			return remote(STTGoogle, c.GoogleSTTModel)
		}
		return localSTT("google key not set; using the local model")
	case STTDeepgram:
		if hasDeepgram {
			return remote(STTDeepgram, c.DeepgramModel)
		}
		return localSTT("deepgram key not set; using the local model")
	case STTSarvam:
		if hasSarvam {
			return remote(STTSarvam, "saarika:v2")
		}
		return localSTT("sarvam key not set; using the local model")
	case STTLocal, "moonshine", "local":
		return localSTT("")
	default: // auto: Google > Deepgram > Sarvam > local
		if hasGoogle {
			return remote(STTGoogle, c.GoogleSTTModel)
		}
		if hasDeepgram {
			return remote(STTDeepgram, c.DeepgramModel)
		}
		if hasSarvam {
			return remote(STTSarvam, "saarika:v2")
		}
		return localSTT("no remote STT key configured")
	}
}

func remote(name, model string) ProviderInfo {
	return ProviderInfo{
		Name:            name,
		Available:       true,
		Languages:       remoteLanguages,
		DefaultLanguage: "en",
		Model:           model,
	}
}

func localSTT(reason string) ProviderInfo {
	if reason == "" {
		reason = "local model"
	}
	return ProviderInfo{
		Name:            STTLocal,
		Available:       true,
		Reason:          reason,
		Languages:       []string{"en"},
		DefaultLanguage: "en",
		Model:           "parakeet-tdt-0.6b-v2-int8",
	}
}

func resolveTTS(c config.Config) ProviderInfo {
	hasSarvam := c.SarvamAPIKey != ""
	switch c.TTSProvider {
	case TTSOff:
		return ProviderInfo{Name: TTSOff, Available: false, Reason: "silent mode"}
	case TTSSarvam:
		if hasSarvam {
			return ProviderInfo{Name: TTSSarvam, Available: true}
		}
		return ProviderInfo{Name: TTSOff, Available: false, Reason: "sarvam key not set"}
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
	hasKey := c.LLMAPIKey != ""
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
// speaking them (decision V3 / ADR 0003).
func (m Modes) SilentMode() bool {
	return m.TTS.Name == TTSOff
}
