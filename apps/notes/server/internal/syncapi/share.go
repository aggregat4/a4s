package syncapi

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"regexp"
	"strings"
	"time"
	// Share tokens name IANA time zones; the server may run without them.
	_ "time/tzdata"
	"unicode/utf8"

	"github.com/aggregat4/a4s/apps/notes/server/internal/registry"
	"github.com/aggregat4/a4s/apps/notes/server/internal/store"
)

const (
	// maxShareBytes is the most one share may send, files included.
	maxShareBytes = 64 << 20
	// shareMemoryBytes is how much of a share is held in memory; the rest
	// waits in temporary files.
	shareMemoryBytes = 8 << 20
	maxLabelLength   = 64
	// createdAtLayout is RFC 3339 with a numeric offset, as devices write it.
	createdAtLayout = "2006-01-02T15:04:05-07:00"
)

// ShareTokenJSON is a share token as the app lists it (notes-spec §12).
type ShareTokenJSON struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	TimeZone string `json:"timeZone"`
	// CreatedAt and LastUsedAt are RFC 3339; LastUsedAt is "" when never used.
	CreatedAt  string `json:"createdAt"`
	LastUsedAt string `json:"lastUsedAt"`
}

type ShareTokensResponse struct {
	Tokens []ShareTokenJSON `json:"tokens"`
}

type CreateShareTokenRequest struct {
	Label    string `json:"label"`
	TimeZone string `json:"timeZone"`
}

// CreateShareTokenResponse holds the token itself, which is shown once.
type CreateShareTokenResponse struct {
	ShareTokenJSON
	Token string `json:"token"`
}

func shareTokenJSON(t store.ShareToken) ShareTokenJSON {
	j := ShareTokenJSON{ID: t.ID, Label: t.Label, TimeZone: t.TimeZone, CreatedAt: t.CreatedAt.Format(time.RFC3339)}
	if !t.LastUsedAt.IsZero() {
		j.LastUsedAt = t.LastUsedAt.Format(time.RFC3339)
	}
	return j
}

func (a api) shareTokens(w http.ResponseWriter, r *http.Request) {
	subject, ok := user(w, r)
	if !ok {
		return
	}
	tokens, err := a.store.ShareTokens(r.Context(), subject)
	if err != nil {
		serverError(w, r, err)
		return
	}
	resp := ShareTokensResponse{Tokens: make([]ShareTokenJSON, 0, len(tokens))}
	for _, t := range tokens {
		resp.Tokens = append(resp.Tokens, shareTokenJSON(t))
	}
	writeJSON(w, http.StatusOK, resp)
}

func (a api) createShareToken(w http.ResponseWriter, r *http.Request) {
	subject, ok := user(w, r)
	if !ok {
		return
	}
	var req CreateShareTokenRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		refuse(w, http.StatusBadRequest, CodeInvalid, "the request is not a share token: "+err.Error())
		return
	}
	label := strings.TrimSpace(req.Label)
	if label == "" || utf8.RuneCountInString(label) > maxLabelLength {
		refuse(w, http.StatusBadRequest, CodeInvalid, fmt.Sprintf("a share token needs a label of at most %d characters", maxLabelLength))
		return
	}
	if !validTimeZone(req.TimeZone) {
		refuse(w, http.StatusBadRequest, CodeInvalid, "timeZone must be an IANA time zone")
		return
	}
	t, token, err := a.store.CreateShareToken(r.Context(), subject, label, req.TimeZone)
	if err != nil {
		serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, CreateShareTokenResponse{ShareTokenJSON: shareTokenJSON(t), Token: token})
}

func validTimeZone(name string) bool {
	if name == "" || name == "Local" {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}

func (a api) revokeShareToken(w http.ResponseWriter, r *http.Request) {
	subject, ok := user(w, r)
	if !ok {
		return
	}
	switch err := a.store.RevokeShareToken(r.Context(), subject, r.PathValue("id")); {
	case errors.Is(err, store.ErrNoShareToken):
		refuse(w, http.StatusNotFound, CodeInvalid, "no such share token")
	case err != nil:
		serverError(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// share makes a note of what the iOS Shortcut sends (notes-spec §8). It
// answers in plain text, which the Shortcut can show as it is.
func (a api) share(w http.ResponseWriter, r *http.Request) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || strings.TrimSpace(token) == "" {
		shareRefused(w, http.StatusUnauthorized, "Notes needs a share token. Set up the Shortcut again from Settings in Notes.")
		return
	}
	subject, t, err := a.store.UseShareToken(r.Context(), strings.TrimSpace(token))
	if errors.Is(err, store.ErrNoShareToken) {
		shareRefused(w, http.StatusUnauthorized, "This share token was revoked or never existed. Set up the Shortcut again from Settings in Notes.")
		return
	}
	if err != nil {
		log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
		shareRefused(w, http.StatusInternalServerError, "Notes could not save this. Try again later.")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxShareBytes)
	err = r.ParseMultipartForm(shareMemoryBytes)
	if r.MultipartForm != nil {
		defer func() { _ = r.MultipartForm.RemoveAll() }()
	}
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		shareRefused(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("Notes takes at most %d MB at a time.", maxShareBytes>>20))
		return
	case err != nil && !errors.Is(err, http.ErrNotMultipart):
		shareRefused(w, http.StatusBadRequest, "Notes could not read what was shared.")
		return
	}
	in := sharedInput{
		Comment: r.PostForm.Get("comment"),
		Title:   r.PostForm.Get("title"),
		Text:    r.PostForm.Get("text"),
		URL:     r.PostForm.Get("url"),
	}
	if r.MultipartForm != nil {
		for _, header := range r.MultipartForm.File["files"] {
			file, err := readSharedFile(header)
			if err != nil {
				shareRefused(w, http.StatusBadRequest, "Notes could not read what was shared.")
				return
			}
			in.Files = append(in.Files, file)
		}
	}

	now := a.now()
	createdAt := now
	if sent := r.PostForm.Get("createdAt"); sent != "" {
		if createdAt, err = time.Parse(time.RFC3339, sent); err != nil {
			shareRefused(w, http.StatusBadRequest, "createdAt must be an RFC 3339 time.")
			return
		}
	}
	text, attachments := in.note()
	if text == "" {
		shareRefused(w, http.StatusBadRequest, "Nothing was shared.")
		return
	}
	zone, err := time.LoadLocation(t.TimeZone)
	if err != nil {
		zone = time.UTC
	}
	created := createdAt.In(zone).Format(createdAtLayout)
	err = a.store.CreateNote(r.Context(), subject, store.NewNote{
		NoteID: newNoteID(createdAt),
		Metadata: registry.Metadata{
			CreatedAt: created,
			TimeZone:  t.TimeZone,
			Device:    t.Label,
			Source:    "share",
			Context:   "share",
		},
		Text:        text,
		WallTime:    created,
		Attachments: attachments,
	})
	if err != nil {
		log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
		shareRefused(w, http.StatusInternalServerError, "Notes could not save this. Try again later.")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	_, _ = io.WriteString(w, "Saved to Notes.")
}

func shareRefused(w http.ResponseWriter, status int, message string) {
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	if status == http.StatusUnauthorized {
		h.Set("WWW-Authenticate", `Bearer realm="notes"`)
	}
	w.WriteHeader(status)
	_, _ = io.WriteString(w, message)
}

func readSharedFile(header *multipart.FileHeader) (sharedFile, error) {
	f := sharedFile{Name: header.Filename, Type: mediaType(header.Header.Get("Content-Type")), Size: header.Size}
	if header.Size > MaxAttachmentBytes {
		return f, nil
	}
	file, err := header.Open()
	if err != nil {
		return f, err
	}
	defer func() { _ = file.Close() }()
	f.Data, err = io.ReadAll(file)
	return f, err
}

// sharedInput is what one share sends.
type sharedInput struct {
	Comment, Title, Text, URL string
	Files                     []sharedFile
}

type sharedFile struct {
	Name, Type string
	Size       int64
	// Data is nil for a file over the attachment limit, which is not read.
	Data []byte
}

// note returns a shared note's text and the attachments it refers to: the
// comment, the title, the text and the URL, each on a line of its own and
// left out when the text has it already, then a line for each file
// (notes-spec §8). A text file holding just the shared text is left out:
// a Shortcut sends its input both as text and as a file.
func (in sharedInput) note() (string, []store.Attachment) {
	comment := strings.TrimSpace(in.Comment)
	title := strings.TrimSpace(in.Title)
	text := strings.TrimSpace(in.Text)
	url := strings.TrimSpace(in.URL)
	var lines []string
	if comment != "" {
		lines = append(lines, comment)
	}
	if title != "" && !strings.HasPrefix(text, title) {
		lines = append(lines, title)
	}
	if text != "" {
		lines = append(lines, text)
	}
	if url != "" && !strings.Contains(text, url) {
		lines = append(lines, url)
	}
	var attachments []store.Attachment
	seen := map[string]bool{}
	for _, f := range in.Files {
		name := f.Name
		if name == "" {
			name = "Shared file"
		}
		if f.Data == nil && f.Size > MaxAttachmentBytes {
			lines = append(lines, fmt.Sprintf("%s was not added: it is larger than %d MB.", name, MaxAttachmentBytes>>20))
			continue
		}
		if len(f.Data) == 0 || (strings.HasPrefix(f.Type, "text/plain") && text != "" && strings.TrimSpace(string(f.Data)) == text) {
			continue
		}
		hash := store.Hash(f.Data)
		if !seen[hash] {
			seen[hash] = true
			attachments = append(attachments, store.Attachment{Hash: hash, MediaType: f.Type, Data: f.Data})
		}
		lines = append(lines, attachmentReference(hash, f.Type, name))
	}
	return strings.Join(lines, "\n"), attachments
}

// imageExtensions are the image types a note shows, with their usual
// extension, as the app has them (notes-spec §11).
var imageExtensions = map[string]string{
	"image/png":  "png",
	"image/jpeg": "jpg",
	"image/gif":  "gif",
	"image/webp": "webp",
	"image/avif": "avif",
}

var extensionPattern = regexp.MustCompile(`\.([A-Za-z0-9]{1,10})$`)

// attachmentReference is the Markdown that refers to an attachment: an
// image for an image type, else a link, as the app writes it.
func attachmentReference(hash, mediaType, name string) string {
	ext, image := imageExtensions[mediaType]
	if !image {
		if m := extensionPattern.FindStringSubmatch(name); m != nil {
			ext = strings.ToLower(m[1])
		}
	}
	target := "attachments/" + hash
	if ext != "" {
		target += "." + ext
	}
	label := name
	if image {
		if i := strings.LastIndex(label, "."); i >= 0 {
			label = label[:i]
		}
	}
	// Brackets would end the label early.
	label = strings.NewReplacer("[", "", "]", "").Replace(label)
	if image {
		return "![" + label + "](" + target + ")"
	}
	return "[" + label + "](" + target + ")"
}

const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// newNoteID returns a ULID made at t, as the app makes note ids.
func newNoteID(t time.Time) string {
	id := make([]byte, 26)
	ms := t.UnixMilli()
	for i := 9; i >= 0; i-- {
		id[i] = crockford[ms%32]
		ms /= 32
	}
	random := make([]byte, 16)
	_, _ = rand.Read(random)
	for i, b := range random {
		id[10+i] = crockford[b%32]
	}
	return string(id)
}
