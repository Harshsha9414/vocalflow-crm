package httpapi

import (
	"errors"
	"net/http"

	"vocalflow/api/internal/repo"
)

func (h *Handlers) getItem(w http.ResponseWriter, r *http.Request) {
	uid, ok := userIDFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "Sign in to continue.", nil)
		return
	}
	user, err := h.repo.UserByID(r.Context(), uid)
	if err != nil || user.BusinessID == nil {
		writeError(w, http.StatusConflict, "ONBOARDING_REQUIRED", "Finish onboarding first.", nil)
		return
	}
	id, ok := objectIDParam(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "BAD_ID", "Item id is not valid.", nil)
		return
	}
	item, err := h.repo.ItemByID(r.Context(), *user.BusinessID, id)
	if err != nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Item not found.", nil)
		return
	}
	movements, err := h.repo.ListMovements(r.Context(), *user.BusinessID, id, 80)
	if err != nil {
		h.log.Error("list movements", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not load stock history.", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"item": item, "movements": movements})
}

func (h *Handlers) deleteItem(w http.ResponseWriter, r *http.Request) {
	uid, ok := userIDFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "Sign in to continue.", nil)
		return
	}
	user, err := h.repo.UserByID(r.Context(), uid)
	if err != nil || user.BusinessID == nil {
		writeError(w, http.StatusConflict, "ONBOARDING_REQUIRED", "Finish onboarding first.", nil)
		return
	}
	id, ok := objectIDParam(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "BAD_ID", "Item id is not valid.", nil)
		return
	}
	if err := h.repo.DeleteItem(r.Context(), *user.BusinessID, id, uid); err != nil {
		switch {
		case errors.Is(err, repo.ErrItemHasHistory):
			writeError(w, http.StatusConflict, "ITEM_HAS_HISTORY", "This item has bills or sales. Sold stock is never deleted.", nil)
		case errors.Is(err, repo.ErrNotFound):
			writeError(w, http.StatusNotFound, "NOT_FOUND", "Item not found.", nil)
		default:
			h.log.Error("delete item", "err", err)
			writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not delete the item.", nil)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
