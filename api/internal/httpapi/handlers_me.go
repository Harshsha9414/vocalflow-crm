package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"

	"vocalflow/api/internal/models"
	"vocalflow/api/internal/onboarding"
	"vocalflow/api/internal/repo"
)

func (h *Handlers) me(w http.ResponseWriter, r *http.Request) {
	uid, ok := userIDFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "Sign in to continue.", nil)
		return
	}

	payload, err := h.mePayload(r.Context(), uid)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "Session is no longer valid.", nil)
			return
		}
		h.log.Error("me payload", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not load your account.", nil)
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

func (h *Handlers) saveBusiness(w http.ResponseWriter, r *http.Request) {
	uid, ok := userIDFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "Sign in to continue.", nil)
		return
	}

	var in map[string]any
	if !decodeJSON(w, r, &in) {
		return
	}

	payload, apiE := h.applyBusinessPatch(r.Context(), uid, in)
	if apiE != nil {
		h.fail(w, apiE)
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

// applyBusinessPatch is shared by the normal PATCH /v1/me/business flow and the
// skip endpoint. A skip is not a bypass: it runs through the same allowlist,
// validation and persistence path as a typed answer.
func (h *Handlers) applyBusinessPatch(ctx context.Context, uid primitive.ObjectID, in map[string]any) (meDTO, *apiErr) {
	set, apiE := h.buildBusinessPatch(in)
	if apiE != nil {
		return meDTO{}, apiE
	}

	user, err := h.repo.UserByID(ctx, uid)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			return meDTO{}, &apiErr{status: http.StatusUnauthorized, code: "AUTH_REQUIRED", message: "Session is no longer valid."}
		}
		h.log.Error("load user", "err", err)
		return meDTO{}, &apiErr{status: http.StatusInternalServerError, code: "INTERNAL", message: "Could not load your account."}
	}

	if _, err := h.repo.SaveBusiness(ctx, user, set); err != nil {
		if errors.Is(err, repo.ErrBusinessExists) {
			return meDTO{}, &apiErr{status: http.StatusConflict, code: "BUSINESS_EXISTS", message: "This account already has a business."}
		}
		h.log.Error("save business", "err", err)
		return meDTO{}, &apiErr{status: http.StatusInternalServerError, code: "INTERNAL", message: "Could not save your business details."}
	}

	payload, err := h.mePayload(ctx, uid)
	if err != nil {
		h.log.Error("me payload after business save", "err", err)
		return meDTO{}, &apiErr{status: http.StatusInternalServerError, code: "INTERNAL", message: "Saved, but the account could not be reloaded."}
	}
	return payload, nil
}

func (h *Handlers) mePayload(ctx context.Context, uid primitive.ObjectID) (meDTO, error) {
	user, err := h.repo.UserByID(ctx, uid)
	if err != nil {
		return meDTO{}, err
	}

	var business *models.Business
	if user.BusinessID != nil {
		business, err = h.repo.BusinessByID(ctx, *user.BusinessID)
		if errors.Is(err, repo.ErrNotFound) {
			business = nil
		} else if err != nil {
			return meDTO{}, err
		}
	}

	return meDTO{
		User:       toUserDTO(user),
		Business:   toBusinessDTO(business),
		Onboarding: onboardingFor(business),
	}, nil
}

var addressKeys = map[string]bool{
	"line1": true, "line2": true, "city": true, "state": true, "pincode": true, "state_code": true,
}

func (h *Handlers) buildBusinessPatch(in map[string]any) (bson.M, *apiErr) {
	if len(in) == 0 {
		return nil, fieldErr("body", "No fields to update.")
	}

	set := bson.M{}
	for k, v := range in {
		switch k {
		case "name":
			s, ok := v.(string)
			if !ok {
				return nil, fieldErr(k, "Company name must be text.")
			}
			s = strings.TrimSpace(s)
			if n := len([]rune(s)); n < 1 || n > 120 {
				return nil, fieldErr(k, "Company name must be 1-120 characters.")
			}
			set["name"] = s
			set["name_normalized"] = normalize(s)

		case "ui_language", "voice_language":
			s, ok := v.(string)
			if !ok || !onboarding.IsLanguage(s) {
				return nil, fieldErr(k, "Language must be en, hi or hinglish.")
			}
			set[k] = s

		case "tts_provider":
			s, ok := v.(string)
			if !ok || (s != "off" && s != "browser" && s != "sarvam") {
				return nil, fieldErr(k, "TTS must be off, browser or sarvam.")
			}
			set[k] = s

		case "industry":
			s, ok := v.(string)
			if !ok || !onboarding.IsIndustry(s) {
				return nil, fieldErr(k, "Unknown industry.")
			}
			set["industry"] = s

		case "gst_enabled", "gst_inclusive", "upi_deferred":
			b, ok := v.(bool)
			if !ok {
				return nil, fieldErr(k, "Must be true or false.")
			}
			set[k] = b

		case "gstin":
			s, ok := v.(string)
			if !ok {
				return nil, fieldErr(k, "GSTIN must be text.")
			}
			s = strings.ToUpper(strings.TrimSpace(s))
			if s != "" && !gstinRe.MatchString(s) {
				return nil, fieldErr(k, "That GSTIN doesn't look right.")
			}
			set["gstin"] = s

		case "state_code":
			s, ok := v.(string)
			if !ok {
				return nil, fieldErr(k, "State code must be text.")
			}
			s = strings.TrimSpace(s)
			if s != "" && !stateRe.MatchString(s) {
				return nil, fieldErr(k, "State code must be two digits.")
			}
			set["state_code"] = s

		case "phone":
			s, ok := v.(string)
			if !ok {
				return nil, fieldErr(k, "Phone must be text.")
			}
			s = strings.TrimSpace(s)
			if s != "" && !phoneRe.MatchString(s) {
				return nil, fieldErr(k, "Phone must be a 10-digit Indian mobile number.")
			}
			set["phone"] = s

		case "upi_id":
			s, ok := v.(string)
			if !ok {
				return nil, fieldErr(k, "UPI ID must be text.")
			}
			s = strings.TrimSpace(s)
			if s != "" && !upiRe.MatchString(s) {
				return nil, fieldErr(k, "That UPI ID doesn't look right.")
			}
			set["upi_id"] = s

		case "invoice_prefix":
			s, ok := v.(string)
			if !ok {
				return nil, fieldErr(k, "Prefix must be text.")
			}
			s = strings.ToUpper(strings.TrimSpace(s))
			if s != "" && !prefixRe.MatchString(s) {
				return nil, fieldErr(k, "Prefix must be 2-4 letters or digits.")
			}
			set["invoice_prefix"] = s

		case "address":
			m, ok := v.(map[string]any)
			if !ok {
				return nil, fieldErr(k, "Address must be an object.")
			}
			addr := bson.M{}
			for ak, av := range m {
				if !addressKeys[ak] {
					return nil, fieldErr("address."+ak, "Unknown address field.")
				}
				s, ok := av.(string)
				if !ok {
					return nil, fieldErr("address."+ak, "Must be text.")
				}
				addr[ak] = strings.TrimSpace(s)
			}
			set["address"] = addr

		default:
			return nil, fieldErr(k, "Unknown field.")
		}
	}

	return set, nil
}
