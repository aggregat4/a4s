package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/aggregat4/a4s/apps/tasklists/server/internal/storage"
	"github.com/aggregat4/a4s/pkg/auth/session"
)

// maxRequestBytes is far more than a push or a snapshot needs. Nginx has the
// same limit (deploy/nginx/sites/tasklists.conf).
const maxRequestBytes = 16 << 20

// Event streams outlive the server's timeouts. Instead, each of their writes
// has a deadline, so a client that stopped reading is noticed.
const (
	eventHeartbeat    = 30 * time.Second
	eventWriteTimeout = 10 * time.Second
)

type jsonResponse map[string]any

type errorResponse struct {
	Error string `json:"error"`
}

type Server struct {
	store       storage.Store
	broadcaster *Broadcaster
	version     string
}

func NewServer(store storage.Store, broadcaster *Broadcaster, version string) *Server {
	return &Server{store: store, broadcaster: broadcaster, version: version}
}

func (s *Server) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/sync/bootstrap", s.handleBootstrap)
	mux.HandleFunc("/sync/push", s.handlePush)
	mux.HandleFunc("/sync/pull", s.handlePull)
	mux.HandleFunc("/sync/reset", s.handleReset)
	mux.HandleFunc("/sync/events", s.handleEvents)
	mux.HandleFunc("/version", s.handleVersion)
	mux.HandleFunc("/healthz", handleHealthz)
}

func (s *Server) handleBootstrap(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	snapshot, err := s.store.GetSnapshot(r.Context(), userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ops, serverSeq, err := s.store.GetOpsSince(r.Context(), userID, 0)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, jsonResponse{
		"datasetGenerationKey": snapshot.DatasetGenerationKey,
		"snapshot":             snapshot.Blob,
		"serverSeq":            serverSeq,
		"ops":                  ops,
	})
}

func (s *Server) handlePush(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	var payload struct {
		ClientID             string       `json:"clientId"`
		DatasetGenerationKey string       `json:"datasetGenerationKey"`
		Ops                  []storage.Op `json:"ops"`
	}
	if err := decodeJSON(w, r, &payload); err != nil {
		log.Printf("sync push decode error: %v", err)
		writeError(w, decodeErrorStatus(err), err)
		return
	}
	if payload.ClientID == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "clientId is required"})
		return
	}
	if payload.DatasetGenerationKey == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "datasetGenerationKey is required"})
		return
	}
	datasetGenerationKey, ok := s.ensureDatasetMatch(r.Context(), userID, payload.DatasetGenerationKey, w)
	if !ok {
		return
	}
	serverSeq, err := s.store.InsertOps(r.Context(), userID, payload.Ops)
	if err != nil {
		log.Printf("sync push insert error client=%s ops=%d: %v", payload.ClientID, len(payload.Ops), err)
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.broadcaster.Notify(userID)
	if err := s.store.UpdateClientCursor(r.Context(), userID, payload.ClientID, serverSeq); err != nil {
		log.Printf("sync push cursor error client=%s seq=%d: %v", payload.ClientID, serverSeq, err)
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, jsonResponse{
		"serverSeq":            serverSeq,
		"datasetGenerationKey": datasetGenerationKey,
	})
}

func (s *Server) handlePull(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	clientID := r.URL.Query().Get("clientId")
	if clientID == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "clientId is required"})
		return
	}
	datasetGenerationKey := r.URL.Query().Get("datasetGenerationKey")
	if datasetGenerationKey == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "datasetGenerationKey is required"})
		return
	}
	currentDatasetGenerationKey, ok := s.ensureDatasetMatch(r.Context(), userID, datasetGenerationKey, w)
	if !ok {
		return
	}
	sinceValue := r.URL.Query().Get("since")
	since := int64(0)
	if sinceValue != "" {
		parsed, err := strconv.ParseInt(sinceValue, 10, 64)
		if err != nil || parsed < 0 {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "since must be a non-negative integer"})
			return
		}
		since = parsed
	}
	ops, serverSeq, err := s.store.GetOpsSince(r.Context(), userID, since)
	if err != nil {
		log.Printf("sync pull error client=%s since=%d: %v", clientID, since, err)
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if err := s.store.UpdateClientCursor(r.Context(), userID, clientID, serverSeq); err != nil {
		log.Printf("sync pull cursor error client=%s seq=%d: %v", clientID, serverSeq, err)
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, jsonResponse{
		"serverSeq":            serverSeq,
		"datasetGenerationKey": currentDatasetGenerationKey,
		"ops":                  ops,
	})
}

func (s *Server) handleReset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	var payload struct {
		ClientID             string `json:"clientId"`
		DatasetGenerationKey string `json:"datasetGenerationKey"`
		Snapshot             string `json:"snapshot"`
	}
	if err := decodeJSON(w, r, &payload); err != nil {
		log.Printf("sync reset decode error: %v", err)
		writeError(w, decodeErrorStatus(err), err)
		return
	}
	if payload.ClientID == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "clientId is required"})
		return
	}
	if payload.DatasetGenerationKey == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "datasetGenerationKey is required"})
		return
	}
	if err := s.store.ReplaceSnapshot(r.Context(), userID, storage.Snapshot{
		DatasetGenerationKey: payload.DatasetGenerationKey,
		Blob:                 payload.Snapshot,
	}); err != nil {
		if errors.Is(err, storage.ErrDatasetGenerationKeyExists) {
			writeJSON(w, http.StatusConflict, errorResponse{Error: err.Error()})
			return
		}
		log.Printf("sync reset error client=%s: %v", payload.ClientID, err)
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.broadcaster.Notify(userID)
	writeJSON(w, http.StatusOK, jsonResponse{
		"serverSeq":            int64(0),
		"datasetGenerationKey": payload.DatasetGenerationKey,
	})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}

	datasetGenerationKey := r.URL.Query().Get("datasetGenerationKey")
	if datasetGenerationKey != "" {
		if _, ok := s.ensureDatasetMatch(r.Context(), userID, datasetGenerationKey, w); !ok {
			return
		}
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	controller := http.NewResponseController(w)
	if err := controller.SetReadDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return
	}
	send := func(event string) error {
		if err := controller.SetWriteDeadline(time.Now().Add(eventWriteTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return err
		}
		if _, err := io.WriteString(w, event); err != nil {
			return err
		}
		return controller.Flush()
	}

	if send(":ok\n\n") != nil {
		return
	}

	ch := s.broadcaster.Add(userID)
	defer s.broadcaster.Remove(userID, ch)

	ctx := r.Context()
	heartbeat := time.NewTicker(eventHeartbeat)
	defer heartbeat.Stop()

	for {
		select {
		case <-ch:
			if send("event: ops\ndata: {}\n\n") != nil {
				return
			}
		case <-heartbeat.C:
			if send(":heartbeat\n\n") != nil {
				return
			}
		case <-ctx.Done():
			return
		case <-s.broadcaster.closed:
			return
		}
	}
}

func handleHealthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	writeJSON(w, http.StatusOK, jsonResponse{
		"status": "ok",
		"time":   time.Now().UTC().Format(time.RFC3339),
	})
}

// handleVersion reports the running service version. The endpoint is session
// authenticated so the version is only visible to signed-in users; the health
// endpoint stays focused on liveness.
func (s *Server) handleVersion(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	if _, ok := requireUserID(w, r); !ok {
		return
	}
	writeJSON(w, http.StatusOK, jsonResponse{
		"version": s.version,
	})
}

func (s *Server) ensureDatasetMatch(ctx context.Context, userID string, clientDatasetGenerationKey string, w http.ResponseWriter) (string, bool) {
	datasetGenerationKey, err := s.store.GetActiveDatasetGenerationKey(ctx, userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return "", false
	}
	if clientDatasetGenerationKey == datasetGenerationKey {
		return datasetGenerationKey, true
	}
	snapshot, err := s.store.GetSnapshot(ctx, userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return "", false
	}
	writeJSON(w, http.StatusConflict, jsonResponse{
		"datasetGenerationKey": snapshot.DatasetGenerationKey,
		"snapshot":             snapshot.Blob,
	})
	return datasetGenerationKey, false
}

func methodNotAllowed(w http.ResponseWriter) {
	writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, errorResponse{Error: err.Error()})
}

func requireUserID(w http.ResponseWriter, r *http.Request) (string, bool) {
	userID, ok := session.UserIDFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "unauthorized"})
		return "", false
	}
	if account := r.Header.Get(accountHeader); account != "" && account != accountID(userID) {
		writeJSON(w, http.StatusPreconditionFailed, errorResponse{Error: "another account is signed in"})
		return "", false
	}
	return userID, true
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBytes))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

func decodeErrorStatus(err error) int {
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusBadRequest
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if payload == nil {
		return
	}
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(payload)
}
