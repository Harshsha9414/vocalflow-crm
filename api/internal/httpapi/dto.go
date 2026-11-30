package httpapi

import "vocalflow/api/internal/models"

type userDTO struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

type businessDTO struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Industry      string         `json:"industry,omitempty"`
	UILanguage    string         `json:"ui_language,omitempty"`
	VoiceLanguage string         `json:"voice_language,omitempty"`
	TTSProvider   string         `json:"tts_provider,omitempty"`
	GSTEnabled    bool           `json:"gst_enabled"`
	GSTInclusive  bool           `json:"gst_inclusive"`
	GSTIN         string         `json:"gstin,omitempty"`
	StateCode     string         `json:"state_code,omitempty"`
	Phone         string         `json:"phone,omitempty"`
	UPIID         string         `json:"upi_id,omitempty"`
	UPIDeferred   bool           `json:"upi_deferred"`
	InvoicePrefix string         `json:"invoice_prefix,omitempty"`
	Address       models.Address `json:"address"`
}

type onboardingDTO struct {
	Required bool   `json:"required"`
	Step     string `json:"step"`
}

type meDTO struct {
	User       userDTO       `json:"user"`
	Business   *businessDTO  `json:"business"`
	Onboarding onboardingDTO `json:"onboarding"`
}

func toUserDTO(u *models.User) userDTO {
	return userDTO{ID: u.ID.Hex(), Email: u.Email, Name: u.Name}
}

func toBusinessDTO(b *models.Business) *businessDTO {
	if b == nil {
		return nil
	}
	return &businessDTO{
		ID:            b.ID.Hex(),
		Name:          b.Name,
		Industry:      b.Industry,
		UILanguage:    b.UILanguage,
		VoiceLanguage: b.VoiceLanguage,
		TTSProvider:   b.TTSProvider,
		GSTEnabled:    b.GSTEnabled,
		GSTInclusive:  b.GSTInclusive,
		GSTIN:         b.GSTIN,
		StateCode:     b.StateCode,
		Phone:         b.Phone,
		UPIID:         b.UPIID,
		UPIDeferred:   b.UPIDeferred,
		InvoicePrefix: b.InvoicePrefix,
		Address:       b.Address,
	}
}

// onboardingFor is the single source of truth for "what does this business still
// need". The client renders `step`; it never decides the order itself.
func onboardingFor(b *models.Business) onboardingDTO {
	if b == nil || b.UILanguage == "" {
		return onboardingDTO{Required: true, Step: "language"}
	}
	if b.Name == "" {
		return onboardingDTO{Required: true, Step: "company_name"}
	}
	if b.Industry == "" {
		return onboardingDTO{Required: true, Step: "industry"}
	}
	if b.UPIID == "" && !b.UPIDeferred {
		return onboardingDTO{Required: true, Step: "upi"}
	}
	return onboardingDTO{Required: false, Step: "done"}
}
