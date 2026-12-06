// Package syncapi is the HTTP side of sync (notes-spec §5.1): the signed-in
// account, pushing operations and pulling them in server order, the
// attachments notes embed (notes-spec §11), and the share tokens that let
// the iOS Shortcut create notes (§8, §12). Every request needs a signed-in
// user, except a share, which needs a share token; each user's data is
// kept apart from everyone else's.
package syncapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/aggregat4/a4s/apps/notes/server/internal/registry"
	"github.com/aggregat4/a4s/apps/notes/server/internal/rga"
	"github.com/aggregat4/a4s/apps/notes/server/internal/store"
	"github.com/aggregat4/a4s/pkg/auth/session"
)

const (
	// PageSize is the most operations one pull returns.
	PageSize = 1000
	// BootstrapPageSize is the most notes one bootstrap page returns.
	BootstrapPageSize = 500
	// A push holds at most this many operations and bytes.
	maxPushOps = 5000
	// maxRecoverNotes is the most note states one recovery batch takes.
	maxRecoverNotes = 500
	maxPushBytes    = 16 << 20
)

var (
	actorPattern  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	noteIDPattern = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{26}$`)
)

// Envelope is an operation on the wire.
type Envelope struct {
	Scope      string          `json:"scope"`
	ResourceID string          `json:"resourceId"`
	Actor      string          `json:"actor"`
	Clock      int64           `json:"clock"`
	WallTime   string          `json:"wallTime"`
	Payload    json.RawMessage `json:"payload"`
	ServerSeq  int64           `json:"serverSeq,omitempty"`
	ReceivedAt string          `json:"receivedAt,omitempty"`
}

// PushRequest names the account the device's notes belong to (notes-spec
// §5.6), so a device never pushes them into another account.
type PushRequest struct {
	Account string     `json:"account"`
	Ops     []Envelope `json:"ops"`
}

type PushResponse struct {
	Generation string `json:"generation"`
	// RestoreRequired names the purged notes the push had operations for.
	// Nothing was stored for them: the device restores each into Trash
	// with a restoreNote answering the purge (notes-spec §4.5).
	RestoreRequired []RestoreRequired `json:"restoreRequired"`
}

type RestoreRequired struct {
	NoteID            string `json:"noteId"`
	PurgedAtServerSeq int64  `json:"purgedAtServerSeq"`
}

type PullResponse struct {
	Generation string     `json:"generation"`
	Ops        []Envelope `json:"ops"`
	// Latest is the highest server sequence of the user's log.
	Latest int64 `json:"latest"`
	// More says that operations after this page are waiting.
	More bool `json:"more"`
}

// BootstrapResponse is a page of the user's states for a new device
// (notes-spec §5.2). The first page has the registry; Latest of the first
// page is where the device pulls from afterwards.
type BootstrapResponse struct {
	Generation string          `json:"generation"`
	Latest     int64           `json:"latest"`
	Registry   json.RawMessage `json:"registry,omitempty"`
	Notes      []NoteState     `json:"notes"`
	// Next is passed as `after` for the next page; "" on the last page.
	Next string `json:"next"`
}

type NoteState struct {
	NoteID string          `json:"noteId"`
	State  json.RawMessage `json:"state"`
	// ModifiedAt is when the note's text last changed (notes-spec §4.6),
	// "" when the server does not know.
	ModifiedAt string `json:"modifiedAt"`
}

// RecoverRequest is a batch of a device's states after a restore from
// backup (notes-spec §5.8). Generation is the one the device learned from
// the server's refusal; the registry comes in one of the batches.
type RecoverRequest struct {
	Account    string          `json:"account"`
	Generation string          `json:"generation"`
	Registry   *registry.State `json:"registry,omitempty"`
	Notes      []RecoverNote   `json:"notes"`
}

type RecoverNote struct {
	NoteID     string    `json:"noteId"`
	State      rga.State `json:"state"`
	ModifiedAt string    `json:"modifiedAt"`
}

type RecoverResponse struct {
	Generation string `json:"generation"`
}

type SessionResponse struct {
	Account string `json:"account"`
}

// ErrorResponse explains a refused request. Code is stable for clients.
type ErrorResponse struct {
	Code       string `json:"error"`
	Message    string `json:"message"`
	Generation string `json:"generation,omitempty"`
}

// Error codes.
const (
	CodeSignedOut          = "signedOut"
	CodeInvalid            = "invalid"
	CodeAccountMismatch    = "accountMismatch"
	CodeGenerationMismatch = "generationMismatch"
	CodeServer             = "server"
)

type api struct {
	store *store.Store
	now   func() time.Time
}

// Register adds the sync routes to mux.
func Register(mux *http.ServeMux, s *store.Store) {
	a := api{store: s, now: time.Now}
	mux.HandleFunc("GET /api/session", a.session)
	mux.HandleFunc("POST /sync/push", a.push)
	mux.HandleFunc("GET /sync/pull", a.pull)
	mux.HandleFunc("GET /sync/bootstrap", a.bootstrap)
	mux.HandleFunc("POST /sync/recover", a.recover)
	mux.HandleFunc("PUT /attachments/{hash}", a.putAttachment)
	mux.HandleFunc("GET /attachments/{hash}", a.getAttachment)
	mux.HandleFunc("POST /attachments/missing", a.missingAttachments)
	mux.HandleFunc("GET /api/share-tokens", a.shareTokens)
	mux.HandleFunc("POST /api/share-tokens", a.createShareToken)
	mux.HandleFunc("DELETE /api/share-tokens/{id}", a.revokeShareToken)
	mux.HandleFunc("POST /api/share", a.share)
}

// RegisterDev adds routes for dev mode only: POST /dev/restore?keep=N
// makes the signed-in user's data what a backup taken at server sequence
// N would restore, so tests simulate a restore for their own user.
func RegisterDev(mux *http.ServeMux, s *store.Store) {
	mux.HandleFunc("POST /dev/restore", func(w http.ResponseWriter, r *http.Request) {
		subject, ok := user(w, r)
		if !ok {
			return
		}
		keep, err := strconv.ParseInt(r.URL.Query().Get("keep"), 10, 64)
		if err != nil || keep < 0 {
			refuse(w, http.StatusBadRequest, CodeInvalid, "keep must be a server sequence, 0 or more")
			return
		}
		if err := s.RestoreTo(r.Context(), subject, keep); err != nil {
			serverError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func refuse(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, ErrorResponse{Code: code, Message: message})
}

func serverError(w http.ResponseWriter, r *http.Request, err error) {
	// The details stay in the log; the client learns only that it failed.
	log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
	refuse(w, http.StatusInternalServerError, CodeServer, "the server could not handle the request")
}

func user(w http.ResponseWriter, r *http.Request) (string, bool) {
	subject, ok := session.UserIDFromContext(r.Context())
	if !ok {
		refuse(w, http.StatusUnauthorized, CodeSignedOut, "sign in to sync")
	}
	return subject, ok
}

func (a api) session(w http.ResponseWriter, r *http.Request) {
	if subject, ok := user(w, r); ok {
		writeJSON(w, http.StatusOK, SessionResponse{Account: subject})
	}
}

func (a api) push(w http.ResponseWriter, r *http.Request) {
	subject, ok := user(w, r)
	if !ok {
		return
	}
	var req PushRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPushBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		refuse(w, http.StatusBadRequest, CodeInvalid, "the request is not a push: "+err.Error())
		return
	}
	if req.Account != subject {
		refuse(w, http.StatusConflict, CodeAccountMismatch, "these notes belong to another account")
		return
	}
	if len(req.Ops) > maxPushOps {
		refuse(w, http.StatusRequestEntityTooLarge, CodeInvalid, fmt.Sprintf("at most %d operations per push", maxPushOps))
		return
	}
	ops := make([]store.Op, 0, len(req.Ops))
	for i, e := range req.Ops {
		if err := validate(e); err != nil {
			refuse(w, http.StatusBadRequest, CodeInvalid, fmt.Sprintf("operation %d: %v", i, err))
			return
		}
		ops = append(ops, store.Op{Scope: e.Scope, ResourceID: e.ResourceID, Actor: e.Actor, Clock: e.Clock, WallTime: e.WallTime, Payload: e.Payload})
	}
	generation, restore, err := a.store.Push(r.Context(), subject, ops)
	switch {
	case errors.Is(err, store.ErrInvalidOp):
		refuse(w, http.StatusBadRequest, CodeInvalid, err.Error())
		return
	case err != nil:
		serverError(w, r, err)
		return
	}
	resp := PushResponse{Generation: generation, RestoreRequired: make([]RestoreRequired, 0, len(restore))}
	for _, rr := range restore {
		resp.RestoreRequired = append(resp.RestoreRequired, RestoreRequired{NoteID: rr.NoteID, PurgedAtServerSeq: rr.PurgedAtServerSeq})
	}
	writeJSON(w, http.StatusOK, resp)
}

func (a api) recover(w http.ResponseWriter, r *http.Request) {
	subject, ok := user(w, r)
	if !ok {
		return
	}
	var req RecoverRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPushBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		refuse(w, http.StatusBadRequest, CodeInvalid, "the request is not a recovery: "+err.Error())
		return
	}
	if req.Account != subject {
		refuse(w, http.StatusConflict, CodeAccountMismatch, "these notes belong to another account")
		return
	}
	if len(req.Notes) > maxRecoverNotes {
		refuse(w, http.StatusRequestEntityTooLarge, CodeInvalid, fmt.Sprintf("at most %d notes per recovery", maxRecoverNotes))
		return
	}
	notes := make([]store.RecoveredNote, 0, len(req.Notes))
	for i, n := range req.Notes {
		if !noteIDPattern.MatchString(n.NoteID) {
			refuse(w, http.StatusBadRequest, CodeInvalid, fmt.Sprintf("note %d: noteId must be a note id", i))
			return
		}
		notes = append(notes, store.RecoveredNote{NoteID: n.NoteID, State: n.State, ModifiedAt: n.ModifiedAt})
	}
	generation, err := a.store.Recover(r.Context(), subject, req.Generation, req.Registry, notes)
	switch {
	case errors.Is(err, store.ErrGenerationMismatch):
		writeJSON(w, http.StatusConflict, ErrorResponse{Code: CodeGenerationMismatch, Message: "the server was restored from a backup again", Generation: generation})
	case errors.Is(err, store.ErrInvalidState):
		refuse(w, http.StatusBadRequest, CodeInvalid, err.Error())
	case err != nil:
		serverError(w, r, err)
	default:
		writeJSON(w, http.StatusOK, RecoverResponse{Generation: generation})
	}
}

// validate checks an operation's envelope and that its payload is an
// operation of its scope, made by the actor and with the clock it names.
func validate(e Envelope) error {
	if !actorPattern.MatchString(e.Actor) {
		return errors.New("actor must be 1 to 64 letters, digits, - or _")
	}
	if e.Clock < 1 {
		return errors.New("clock must be positive")
	}
	if _, err := time.Parse(time.RFC3339, e.WallTime); err != nil {
		return errors.New("wallTime must be an RFC 3339 time")
	}
	switch e.Scope {
	case store.ScopeNote:
		if !noteIDPattern.MatchString(e.ResourceID) {
			return errors.New("resourceId must be a note id")
		}
		var op rga.Operation
		if err := json.Unmarshal(e.Payload, &op); err != nil {
			return fmt.Errorf("payload: %w", err)
		}
		if err := op.Validate(); err != nil {
			return err
		}
		if op.ActorID != e.Actor || op.Lamport != e.Clock {
			return errors.New("payload actor and lamport must match the envelope")
		}
	case store.ScopeRegistry:
		if e.ResourceID != store.ScopeRegistry {
			return errors.New(`resourceId must be "registry"`)
		}
		var op registry.Operation
		if err := json.Unmarshal(e.Payload, &op); err != nil {
			return fmt.Errorf("payload: %w", err)
		}
		if err := op.Validate(); err != nil {
			return err
		}
		if op.ActorID != e.Actor || op.Lamport != e.Clock {
			return errors.New("payload actor and lamport must match the envelope")
		}
		if !noteIDPattern.MatchString(op.NoteID) {
			return errors.New("noteId must be a note id")
		}
		if op.Type == registry.OpRestoreNote {
			if op.PurgedAtServerSeq < 1 {
				return errors.New("restoreNote needs the purgedAtServerSeq it answers")
			}
			if _, err := rga.LoadState("", *op.State); err != nil {
				return fmt.Errorf("restoreNote state: %w", err)
			}
		}
	default:
		return errors.New(`scope must be "note" or "registry"`)
	}
	return nil
}

func (a api) pull(w http.ResponseWriter, r *http.Request) {
	subject, ok := user(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	since, err := strconv.ParseInt(q.Get("since"), 10, 64)
	if err != nil || since < 0 {
		refuse(w, http.StatusBadRequest, CodeInvalid, "since must be a server sequence, 0 or more")
		return
	}
	clientID := q.Get("clientId")
	if clientID != "" && !actorPattern.MatchString(clientID) {
		refuse(w, http.StatusBadRequest, CodeInvalid, "clientId must be an actor id")
		return
	}
	page, err := a.store.Pull(r.Context(), subject, clientID, since, PageSize)
	if err != nil {
		serverError(w, r, err)
		return
	}
	// A cursor counts only in the generation it was made in, and never
	// past the end of the log: the device recovers instead (notes-spec §5.8).
	if generation := q.Get("generation"); (generation != "" && generation != page.Generation) || since > page.Latest {
		writeJSON(w, http.StatusConflict, ErrorResponse{Code: CodeGenerationMismatch, Message: "the server was restored from a backup", Generation: page.Generation})
		return
	}
	resp := PullResponse{Generation: page.Generation, Ops: make([]Envelope, 0, len(page.Ops)), Latest: page.Latest}
	for _, op := range page.Ops {
		resp.Ops = append(resp.Ops, Envelope{
			Scope: op.Scope, ResourceID: op.ResourceID, Actor: op.Actor, Clock: op.Clock, WallTime: op.WallTime,
			Payload: op.Payload, ServerSeq: op.ServerSeq, ReceivedAt: op.ReceivedAt.Format(time.RFC3339Nano),
		})
	}
	if n := len(page.Ops); n > 0 {
		resp.More = page.Ops[n-1].ServerSeq < page.Latest
	}
	writeJSON(w, http.StatusOK, resp)
}

func (a api) bootstrap(w http.ResponseWriter, r *http.Request) {
	subject, ok := user(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	after := q.Get("after")
	if after != "" && !noteIDPattern.MatchString(after) {
		refuse(w, http.StatusBadRequest, CodeInvalid, "after must be a note id")
		return
	}
	snap, err := a.store.Bootstrap(r.Context(), subject, after, BootstrapPageSize)
	if err != nil {
		serverError(w, r, err)
		return
	}
	// The pages of one bootstrap belong to one generation.
	if generation := q.Get("generation"); generation != "" && generation != snap.Generation {
		writeJSON(w, http.StatusConflict, ErrorResponse{Code: CodeGenerationMismatch, Message: "the server was restored from a backup", Generation: snap.Generation})
		return
	}
	resp := BootstrapResponse{Generation: snap.Generation, Latest: snap.Latest, Registry: snap.Registry, Notes: make([]NoteState, 0, len(snap.Notes)), Next: snap.Next}
	for _, n := range snap.Notes {
		note := NoteState{NoteID: n.NoteID, State: n.State}
		if !n.ModifiedAt.IsZero() {
			note.ModifiedAt = n.ModifiedAt.Format(time.RFC3339Nano)
		}
		resp.Notes = append(resp.Notes, note)
	}
	writeJSON(w, http.StatusOK, resp)
}
