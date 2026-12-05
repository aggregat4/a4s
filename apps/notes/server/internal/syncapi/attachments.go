package syncapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"

	"github.com/aggregat4/a4s/apps/notes/server/internal/store"
)

const (
	// MaxAttachmentBytes is the largest attachment (notes-spec §11), the
	// server's request limit.
	MaxAttachmentBytes = 16 << 20
	// maxMissingHashes is the most hashes one missing check takes.
	maxMissingHashes = 1000
)

var hashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// inlineTypes are the attachment types shown in the page. Every other type
// is served as a download, so an uploaded page or script cannot run in the
// app's origin.
var inlineTypes = map[string]bool{
	"image/png":  true,
	"image/jpeg": true,
	"image/gif":  true,
	"image/webp": true,
	"image/avif": true,
}

// MissingRequest lists attachments a device holds.
type MissingRequest struct {
	Hashes []string `json:"hashes"`
}

// MissingResponse lists those the server does not have.
type MissingResponse struct {
	Missing []string `json:"missing"`
}

func (a api) putAttachment(w http.ResponseWriter, r *http.Request) {
	subject, ok := user(w, r)
	if !ok {
		return
	}
	hash := r.PathValue("hash")
	if !hashPattern.MatchString(hash) {
		refuse(w, http.StatusBadRequest, CodeInvalid, "an attachment is named by the SHA-256 of its bytes, in lower-case hex")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxAttachmentBytes))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		refuse(w, http.StatusRequestEntityTooLarge, CodeInvalid, fmt.Sprintf("an attachment is at most %d bytes", MaxAttachmentBytes))
		return
	}
	if err != nil {
		refuse(w, http.StatusBadRequest, CodeInvalid, "the attachment could not be read")
		return
	}
	err = a.store.PutAttachment(r.Context(), subject, store.Attachment{Hash: hash, MediaType: mediaType(r.Header.Get("Content-Type")), Data: data})
	switch {
	case errors.Is(err, store.ErrHashMismatch):
		refuse(w, http.StatusBadRequest, CodeInvalid, "the attachment's bytes do not have the hash it is named by")
	case err != nil:
		serverError(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// mediaType is the type an attachment is stored with: the upload's, without
// parameters, or a generic one.
func mediaType(contentType string) string {
	t, _, err := mime.ParseMediaType(contentType)
	if err != nil || !strings.Contains(t, "/") {
		return "application/octet-stream"
	}
	return t
}

func (a api) getAttachment(w http.ResponseWriter, r *http.Request) {
	subject, ok := user(w, r)
	if !ok {
		return
	}
	hash := r.PathValue("hash")
	if !hashPattern.MatchString(hash) {
		refuse(w, http.StatusNotFound, CodeInvalid, "no such attachment")
		return
	}
	att, err := a.store.Attachment(r.Context(), subject, hash)
	switch {
	case errors.Is(err, store.ErrNotFound):
		refuse(w, http.StatusNotFound, CodeInvalid, "no such attachment")
		return
	case err != nil:
		serverError(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", att.MediaType)
	h.Set("X-Content-Type-Options", "nosniff")
	// Whatever was uploaded, it runs nothing and loads nothing.
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	if !inlineTypes[att.MediaType] {
		h.Set("Content-Disposition", "attachment")
	}
	// An attachment never changes, but it is the user's own.
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	h.Set("ETag", `"`+hash+`"`)
	if r.Header.Get("If-None-Match") == `"`+hash+`"` {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = w.Write(att.Data)
}

func (a api) missingAttachments(w http.ResponseWriter, r *http.Request) {
	subject, ok := user(w, r)
	if !ok {
		return
	}
	var req MissingRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPushBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		refuse(w, http.StatusBadRequest, CodeInvalid, "the request is not a list of hashes: "+err.Error())
		return
	}
	if len(req.Hashes) > maxMissingHashes {
		refuse(w, http.StatusRequestEntityTooLarge, CodeInvalid, fmt.Sprintf("at most %d hashes per request", maxMissingHashes))
		return
	}
	for i, h := range req.Hashes {
		if !hashPattern.MatchString(h) {
			refuse(w, http.StatusBadRequest, CodeInvalid, fmt.Sprintf("hash %d is not a SHA-256 in lower-case hex", i))
			return
		}
	}
	missing, err := a.store.MissingAttachments(r.Context(), subject, req.Hashes)
	if err != nil {
		serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, MissingResponse{Missing: missing})
}
