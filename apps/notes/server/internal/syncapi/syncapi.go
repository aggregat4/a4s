// Package syncapi is the HTTP side of sync (notes-spec §5.1): the signed-in
// account, pushing operations and pulling them in server order. Every
// request needs a signed-in user; their data is kept apart from everyone
// else's.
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
	maxPushOps   = 5000
	maxPushBytes = 16 << 20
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

type api struct{ store *store.Store }

// Register adds the sync routes to mux.
func Register(mux *http.ServeMux, s *store.Store) {
	a := api{store: s}
	mux.HandleFunc("GET /api/session", a.session)
	mux.HandleFunc("POST /sync/push", a.push)
	mux.HandleFunc("GET /sync/pull", a.pull)
	mux.HandleFunc("GET /sync/bootstrap", a.bootstrap)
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
	generation, err := a.store.Push(r.Context(), subject, ops)
	if err != nil {
		serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, PushResponse{Generation: generation})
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
		// Purging, and restoring a purged note, come with Trash in
		// milestone 4 (notes-spec §4.5).
		if op.Type == registry.OpPurgeNote || op.Type == registry.OpRestoreNote {
			return fmt.Errorf("%s is not supported yet", op.Type)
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
