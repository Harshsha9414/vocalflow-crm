package httpapi

import (
	"io"
	"net/http"
	"strings"
)

const maxDocumentBytes = 8 << 20

// triageDocument is the intake gate for supplier bill photos and PDFs. It runs
// one low-resolution Decisions pass and rejects junk before any OCR/extraction.
func (h *Handlers) triageDocument(w http.ResponseWriter, r *http.Request) {
	if h.decisions == nil || !h.decisions.Available() {
		writeError(w, http.StatusServiceUnavailable, "TRIAGE_UNAVAILABLE",
			"Document intake is not configured yet.", nil)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxDocumentBytes+(1<<20))
	if err := r.ParseMultipartForm(maxDocumentBytes); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "BAD_DOCUMENT",
			"Upload one image or PDF file.", nil)
		return
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		file, header, err = r.FormFile("document")
	}
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "BAD_DOCUMENT",
			"Choose a supplier bill, receipt or stock list to upload.", nil)
		return
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, maxDocumentBytes))
	if err != nil || len(data) == 0 {
		writeError(w, http.StatusUnprocessableEntity, "BAD_DOCUMENT",
			"That file could not be read. Try another photo or PDF.", nil)
		return
	}

	mimeType := header.Header.Get("Content-Type")
	if strings.TrimSpace(mimeType) == "" {
		mimeType = http.DetectContentType(data)
	}

	triage, _, err := h.decisions.TriageDocument(r.Context(), mimeType, data)
	if err != nil {
		h.log.Warn("document triage failed", "err", err, "mime", mimeType, "bytes", len(data))
		writeError(w, http.StatusBadGateway, "TRIAGE_FAILED",
			"We could not check that document. Try again.", nil)
		return
	}
	if !triage.Accept() {
		message := "Upload a clear photo of a supplier bill, payment receipt or stock list."
		if triage.DocType != "" && triage.DocType != "unrelated" {
			message = "That document is too blurry or cropped. Retake it in good light with the full page visible."
		}
		writeError(w, http.StatusUnprocessableEntity, "DOCUMENT_REJECTED", message, map[string]any{
			"doc_type":   triage.DocType,
			"legibility": triage.Legibility,
			"has_totals": triage.HasTotalsItems,
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"document": triage,
		"accepted": true,
	})
}
