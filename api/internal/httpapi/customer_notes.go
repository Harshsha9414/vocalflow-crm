package httpapi

import (
	"net/http"
	"strings"

	"go.mongodb.org/mongo-driver/bson/primitive"

	"vocalflow/api/internal/models"
)

type noteRequest struct {
	Body string `json:"body"`
}

func (h *Handlers) listNotes(w http.ResponseWriter, r *http.Request) {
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
	customerID, ok := objectIDParam(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "BAD_ID", "Customer id is not valid.", nil)
		return
	}
	if _, err := h.repo.CustomerByID(r.Context(), *user.BusinessID, customerID); err != nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Customer not found.", nil)
		return
	}
	notes, err := h.repo.ListNotes(r.Context(), *user.BusinessID, customerID, 100)
	if err != nil {
		h.log.Error("list notes", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not load notes.", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"notes": notes})
}

func (h *Handlers) createNote(w http.ResponseWriter, r *http.Request) {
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
	customerID, ok := objectIDParam(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "BAD_ID", "Customer id is not valid.", nil)
		return
	}
	if _, err := h.repo.CustomerByID(r.Context(), *user.BusinessID, customerID); err != nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Customer not found.", nil)
		return
	}
	var req noteRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	body := strings.TrimSpace(req.Body)
	if body == "" {
		h.fail(w, fieldErr("body", "Write a note first."))
		return
	}
	if len([]rune(body)) > 2000 {
		h.fail(w, fieldErr("body", "Keep the note under 2000 characters."))
		return
	}
	note, err := h.repo.CreateNote(r.Context(), &models.Note{
		ID:         primitive.NewObjectID(),
		BusinessID: *user.BusinessID,
		CustomerID: customerID,
		Body:       body,
		CreatedBy:  user.ID,
		CreatedVia: "typed",
	})
	if err != nil {
		h.log.Error("create note", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Could not save the note.", nil)
		return
	}
	writeJSON(w, http.StatusCreated, note)
}

func (h *Handlers) deleteNote(w http.ResponseWriter, r *http.Request) {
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
	customerID, ok := objectIDParam(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "BAD_ID", "Customer id is not valid.", nil)
		return
	}
	noteID, ok := objectIDParam(r, "noteId")
	if !ok {
		writeError(w, http.StatusBadRequest, "BAD_ID", "Note id is not valid.", nil)
		return
	}
	if err := h.repo.DeleteNote(r.Context(), *user.BusinessID, customerID, noteID); err != nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Note not found.", nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func objectIDParam(r *http.Request, key string) (primitive.ObjectID, bool) {
	id, err := primitive.ObjectIDFromHex(r.PathValue(key))
	if err != nil {
		return primitive.NilObjectID, false
	}
	return id, true
}
