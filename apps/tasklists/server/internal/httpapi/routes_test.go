package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aggregat4/a4s/apps/tasklists/server/internal/storage"
	"github.com/aggregat4/a4s/pkg/auth/session"
)

type bootstrapResponse struct {
	DatasetGenerationKey string `json:"datasetGenerationKey"`
	Snapshot             string `json:"snapshot"`
	ServerSeq            int64  `json:"serverSeq"`
}

type pushCursorStore struct {
	lastCursorClientID string
	lastCursorUserID   string
	lastCursorSeq      int64
}

func (s *pushCursorStore) Init(context.Context) error { return nil }
func (s *pushCursorStore) Close() error               { return nil }
func (s *pushCursorStore) InsertOps(context.Context, string, []storage.Op) (int64, error) {
	return 42, nil
}
func (s *pushCursorStore) GetOpsSince(context.Context, string, int64) ([]storage.Op, int64, error) {
	return nil, 0, nil
}
func (s *pushCursorStore) GetActiveDatasetGenerationKey(context.Context, string) (string, error) {
	return "dataset-1", nil
}
func (s *pushCursorStore) GetSnapshot(context.Context, string) (storage.Snapshot, error) {
	return storage.Snapshot{DatasetGenerationKey: "dataset-1", Blob: "{}"}, nil
}
func (s *pushCursorStore) ReplaceSnapshot(context.Context, string, storage.Snapshot) error {
	return nil
}
func (s *pushCursorStore) TouchClient(context.Context, string, string) error { return nil }
func (s *pushCursorStore) UpdateClientCursor(_ context.Context, userID string, clientID string, serverSeq int64) error {
	s.lastCursorUserID = userID
	s.lastCursorClientID = clientID
	s.lastCursorSeq = serverSeq
	return nil
}

func newTestMux(t *testing.T) *http.ServeMux {
	t.Helper()
	mux, _ := newTestMuxWithBroadcaster(t)
	return mux
}

func newTestMuxWithBroadcaster(t *testing.T) (*http.ServeMux, *Broadcaster) {
	t.Helper()
	store := newTestStore(t)
	broadcaster := NewBroadcaster()
	server := NewServer(store, broadcaster, "v9.9.9-test")
	mux := http.NewServeMux()
	server.RegisterRoutes(mux)
	return mux, broadcaster
}

func newTestStore(t *testing.T) storage.Store {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "test.db")
	store, err := storage.OpenSQLite(path)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := store.Init(t.Context()); err != nil {
		t.Fatalf("init sqlite: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

type sseRecorder struct {
	mu     sync.Mutex
	header http.Header
	body   bytes.Buffer
	writes chan struct{}
}

func newSSERecorder() *sseRecorder {
	return &sseRecorder{
		header: make(http.Header),
		writes: make(chan struct{}, 2),
	}
}

func (r *sseRecorder) Header() http.Header {
	return r.header
}

func (r *sseRecorder) WriteHeader(int) {}

func (r *sseRecorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	n, err := r.body.Write(p)
	r.mu.Unlock()
	if err == nil {
		r.writes <- struct{}{}
	}
	return n, err
}

func (r *sseRecorder) Flush() {}

func (r *sseRecorder) BodyString() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.body.String()
}

func waitForSSEWrite(t *testing.T, recorder *sseRecorder) {
	t.Helper()
	select {
	case <-recorder.writes:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for SSE write")
	}
}

func waitForSSESubscriber(t *testing.T, broadcaster *Broadcaster, userID string) {
	t.Helper()
	timeout := time.NewTimer(time.Second)
	defer timeout.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()

	for {
		broadcaster.mu.RLock()
		count := len(broadcaster.conns[userID])
		broadcaster.mu.RUnlock()
		if count > 0 {
			return
		}
		select {
		case <-timeout.C:
			t.Fatal("timed out waiting for SSE subscriber")
		case <-ticker.C:
		}
	}
}

func waitForSSEHandler(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for SSE handler to stop")
	}
}

func TestBootstrapEmpty(t *testing.T) {
	mux := newTestMux(t)

	resp := doRequest(t, mux, http.MethodGet, "/sync/bootstrap", nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("status: got %d", resp.Code)
	}
	var payload struct {
		DatasetGenerationKey string `json:"datasetGenerationKey"`
		Snapshot             string `json:"snapshot"`
		ServerSeq            int64  `json:"serverSeq"`
		Ops                  []any  `json:"ops"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload.DatasetGenerationKey == "" {
		t.Fatalf("datasetGenerationKey should be set")
	}
	if payload.ServerSeq != 0 {
		t.Fatalf("serverSeq: got %d", payload.ServerSeq)
	}
	if len(payload.Ops) != 0 {
		t.Fatalf("ops length: got %d", len(payload.Ops))
	}
}

func TestPushPullRoundTrip(t *testing.T) {
	mux := newTestMux(t)

	bootstrap := fetchBootstrap(t, mux)
	body := map[string]any{
		"clientId":             "client-1",
		"datasetGenerationKey": bootstrap.DatasetGenerationKey,
		"ops": []map[string]any{
			{
				"scope":      "list",
				"resourceId": "list-1",
				"actor":      "actor-1",
				"clock":      1,
				"payload":    map[string]any{"type": "insert", "itemId": "item-1"},
			},
		},
	}
	requestBody, _ := json.Marshal(body)
	resp := doRequest(t, mux, http.MethodPost, "/sync/push", requestBody)
	if resp.Code != http.StatusOK {
		t.Fatalf("push status: got %d", resp.Code)
	}

	pullResp := doRequest(t, mux, http.MethodGet, "/sync/pull?since=0&clientId=client-1&datasetGenerationKey="+bootstrap.DatasetGenerationKey, nil)
	if pullResp.Code != http.StatusOK {
		t.Fatalf("pull status: got %d", pullResp.Code)
	}
	var pullPayload struct {
		DatasetGenerationKey string       `json:"datasetGenerationKey"`
		ServerSeq            int64        `json:"serverSeq"`
		Ops                  []storage.Op `json:"ops"`
	}
	if err := json.NewDecoder(pullResp.Body).Decode(&pullPayload); err != nil {
		t.Fatalf("decode pull: %v", err)
	}
	if pullPayload.DatasetGenerationKey != bootstrap.DatasetGenerationKey {
		t.Fatalf("datasetGenerationKey mismatch: %s", pullPayload.DatasetGenerationKey)
	}
	if pullPayload.ServerSeq == 0 {
		t.Fatalf("serverSeq not updated")
	}
	if len(pullPayload.Ops) != 1 {
		t.Fatalf("ops length: got %d", len(pullPayload.Ops))
	}
	if pullPayload.Ops[0].Scope != "list" || pullPayload.Ops[0].Resource != "list-1" {
		t.Fatalf("unexpected op metadata: %+v", pullPayload.Ops[0])
	}
}

func TestPushDedupe(t *testing.T) {
	mux := newTestMux(t)

	bootstrap := fetchBootstrap(t, mux)
	body := map[string]any{
		"clientId":             "client-1",
		"datasetGenerationKey": bootstrap.DatasetGenerationKey,
		"ops": []map[string]any{
			{
				"scope":      "list",
				"resourceId": "list-1",
				"actor":      "actor-1",
				"clock":      1,
				"payload":    map[string]any{"type": "insert", "itemId": "item-1"},
			},
		},
	}
	requestBody, _ := json.Marshal(body)
	doRequest(t, mux, http.MethodPost, "/sync/push", requestBody)
	doRequest(t, mux, http.MethodPost, "/sync/push", requestBody)

	pullResp := doRequest(t, mux, http.MethodGet, "/sync/pull?since=0&clientId=client-1&datasetGenerationKey="+bootstrap.DatasetGenerationKey, nil)
	var pullPayload struct {
		Ops []storage.Op `json:"ops"`
	}
	if err := json.NewDecoder(pullResp.Body).Decode(&pullPayload); err != nil {
		t.Fatalf("decode pull: %v", err)
	}
	if len(pullPayload.Ops) != 1 {
		t.Fatalf("ops length: got %d", len(pullPayload.Ops))
	}
}

func TestPullMissingClientID(t *testing.T) {
	mux := newTestMux(t)

	resp := doRequest(t, mux, http.MethodGet, "/sync/pull?since=0&datasetGenerationKey=missing", nil)
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("status: got %d", resp.Code)
	}
}

func TestPushMissingClientID(t *testing.T) {
	mux := newTestMux(t)

	body := map[string]any{
		"datasetGenerationKey": "dataset-x",
		"ops": []map[string]any{
			{
				"scope":      "list",
				"resourceId": "list-1",
				"actor":      "actor-1",
				"clock":      1,
				"payload":    map[string]any{"type": "insert", "itemId": "item-1"},
			},
		},
	}
	requestBody, _ := json.Marshal(body)
	resp := doRequest(t, mux, http.MethodPost, "/sync/push", requestBody)
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("status: got %d", resp.Code)
	}
}

func TestResetSnapshot(t *testing.T) {
	mux := newTestMux(t)

	bootstrap := fetchBootstrap(t, mux)
	resetPayload := map[string]any{
		"clientId":             "client-1",
		"datasetGenerationKey": "dataset-new",
		"snapshot":             `{"schema":"net.aggregat4.tasklist.snapshot@v1","data":{"registry":{"clock":0,"entries":[]},"lists":[]}}`,
	}
	body, _ := json.Marshal(resetPayload)
	resp := doRequest(t, mux, http.MethodPost, "/sync/reset", body)
	if resp.Code != http.StatusOK {
		t.Fatalf("reset status: got %d", resp.Code)
	}

	after := fetchBootstrap(t, mux)
	if after.DatasetGenerationKey == bootstrap.DatasetGenerationKey {
		t.Fatalf("datasetGenerationKey should change after reset")
	}
	if after.DatasetGenerationKey != "dataset-new" {
		t.Fatalf("unexpected datasetGenerationKey: %s", after.DatasetGenerationKey)
	}
}

func TestResetRejectsDuplicateDatasetGenerationKey(t *testing.T) {
	mux := newTestMux(t)
	bootstrap := fetchBootstrap(t, mux)

	resetPayload := map[string]any{
		"clientId":             "client-1",
		"datasetGenerationKey": bootstrap.DatasetGenerationKey,
		"snapshot":             `{"schema":"net.aggregat4.tasklist.snapshot@v1","data":{"registry":{"clock":0,"entries":[]},"lists":[]}}`,
	}
	body, _ := json.Marshal(resetPayload)
	resp := doRequest(t, mux, http.MethodPost, "/sync/reset", body)
	if resp.Code != http.StatusConflict {
		t.Fatalf("reset status: got %d", resp.Code)
	}
}

func TestPullDatasetMismatch(t *testing.T) {
	mux := newTestMux(t)

	resp := doRequest(t, mux, http.MethodGet, "/sync/pull?since=0&clientId=client-1&datasetGenerationKey=wrong", nil)
	if resp.Code != http.StatusConflict {
		t.Fatalf("status: got %d", resp.Code)
	}
	var payload struct {
		DatasetGenerationKey string `json:"datasetGenerationKey"`
		Snapshot             string `json:"snapshot"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload.DatasetGenerationKey == "" {
		t.Fatalf("datasetGenerationKey should be returned")
	}
}

func fetchBootstrap(t *testing.T, mux *http.ServeMux) bootstrapResponse {
	t.Helper()
	resp := doRequest(t, mux, http.MethodGet, "/sync/bootstrap", nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("bootstrap status: got %d", resp.Code)
	}
	var payload bootstrapResponse
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatalf("decode bootstrap: %v", err)
	}
	if payload.DatasetGenerationKey == "" {
		t.Fatalf("datasetGenerationKey missing")
	}
	return payload
}

func doRequest(t *testing.T, mux *http.ServeMux, method, path string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req = req.WithContext(session.ContextWithUserID(req.Context(), "user-1"))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, req)
	return recorder
}

func TestHealthz(t *testing.T) {
	mux := newTestMux(t)
	resp := doRequest(t, mux, http.MethodGet, "/healthz", nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("status: got %d", resp.Code)
	}
}

func TestVersion(t *testing.T) {
	mux := newTestMux(t)
	resp := doRequest(t, mux, http.MethodGet, "/version", nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("status: got %d", resp.Code)
	}
	var payload struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload.Version != "v9.9.9-test" {
		t.Fatalf("version: got %q", payload.Version)
	}
}

func TestVersionRequiresAuthentication(t *testing.T) {
	mux := newTestMux(t)
	req := httptest.NewRequest(http.MethodGet, "/version", nil)
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status: got %d", recorder.Code)
	}
}

func TestTwoClientsSync(t *testing.T) {
	mux := newTestMux(t)
	bootstrap := fetchBootstrap(t, mux)
	payload := map[string]any{
		"clientId":             "client-a",
		"datasetGenerationKey": bootstrap.DatasetGenerationKey,
		"ops": []map[string]any{
			{
				"scope":      "registry",
				"resourceId": "registry",
				"actor":      "actor-a",
				"clock":      1,
				"payload": map[string]any{
					"type":   "createList",
					"listId": "list-1",
					"title":  "Inbox",
				},
			},
		},
	}
	body, _ := json.Marshal(payload)
	doRequest(t, mux, http.MethodPost, "/sync/push", body)
	pullResp := doRequest(t, mux, http.MethodGet, "/sync/pull?since=0&clientId=client-b&datasetGenerationKey="+bootstrap.DatasetGenerationKey, nil)
	var pullPayload struct {
		ServerSeq int64        `json:"serverSeq"`
		Ops       []storage.Op `json:"ops"`
	}
	if err := json.NewDecoder(pullResp.Body).Decode(&pullPayload); err != nil {
		t.Fatalf("decode pull: %v", err)
	}
	if pullPayload.ServerSeq == 0 {
		t.Fatalf("serverSeq not updated")
	}
	if len(pullPayload.Ops) != 1 {
		t.Fatalf("ops length: got %d", len(pullPayload.Ops))
	}

	pullResp2 := doRequest(t, mux, http.MethodGet, "/sync/pull?since="+strconv.FormatInt(pullPayload.ServerSeq, 10)+"&clientId=client-b&datasetGenerationKey="+bootstrap.DatasetGenerationKey, nil)
	var pullPayload2 struct {
		Ops []storage.Op `json:"ops"`
	}
	if err := json.NewDecoder(pullResp2.Body).Decode(&pullPayload2); err != nil {
		t.Fatalf("decode pull: %v", err)
	}
	if len(pullPayload2.Ops) != 0 {
		t.Fatalf("ops length: got %d", len(pullPayload2.Ops))
	}
}

func TestPushUpdatesClientCursor(t *testing.T) {
	store := &pushCursorStore{}
	server := NewServer(store, NewBroadcaster(), "v9.9.9-test")
	mux := http.NewServeMux()
	server.RegisterRoutes(mux)

	body := map[string]any{
		"clientId":             "client-1",
		"datasetGenerationKey": "dataset-1",
		"ops": []map[string]any{
			{
				"scope":      "list",
				"resourceId": "list-1",
				"actor":      "actor-1",
				"clock":      1,
				"payload":    map[string]any{"type": "insert", "itemId": "item-1"},
			},
		},
	}
	requestBody, _ := json.Marshal(body)
	resp := doRequest(t, mux, http.MethodPost, "/sync/push", requestBody)
	if resp.Code != http.StatusOK {
		t.Fatalf("push status: got %d", resp.Code)
	}
	if store.lastCursorUserID != "user-1" {
		t.Fatalf("cursor user id mismatch: %s", store.lastCursorUserID)
	}
	if store.lastCursorClientID != "client-1" {
		t.Fatalf("cursor client id mismatch: %s", store.lastCursorClientID)
	}
	if store.lastCursorSeq != 42 {
		t.Fatalf("cursor seq mismatch: got %d", store.lastCursorSeq)
	}
}

func TestEventsStream(t *testing.T) {
	mux, broadcaster := newTestMuxWithBroadcaster(t)

	ctx, cancel := context.WithCancel(session.ContextWithUserID(context.Background(), "user-1"))
	req := httptest.NewRequest(http.MethodGet, "/sync/events", nil).WithContext(ctx)
	recorder := newSSERecorder()
	done := make(chan struct{})
	go func() {
		mux.ServeHTTP(recorder, req)
		close(done)
	}()

	waitForSSEWrite(t, recorder)
	waitForSSESubscriber(t, broadcaster, "user-1")
	cancel()
	waitForSSEHandler(t, done)

	body := recorder.BodyString()
	if !strings.Contains(body, ":ok") {
		t.Fatalf("expected initial comment, got:\n%s", body)
	}
}

func TestPushNotifiesBroadcaster(t *testing.T) {
	mux, broadcaster := newTestMuxWithBroadcaster(t)
	bootstrap := fetchBootstrap(t, mux)

	// Start SSE connection
	ctx, cancel := context.WithCancel(session.ContextWithUserID(context.Background(), "user-1"))
	sseReq := httptest.NewRequest(http.MethodGet, "/sync/events", nil).WithContext(ctx)
	sseRecorder := newSSERecorder()
	done := make(chan struct{})
	go func() {
		mux.ServeHTTP(sseRecorder, sseReq)
		close(done)
	}()
	waitForSSEWrite(t, sseRecorder)
	waitForSSESubscriber(t, broadcaster, "user-1")

	// Push ops
	body := map[string]any{
		"clientId":             "client-a",
		"datasetGenerationKey": bootstrap.DatasetGenerationKey,
		"ops": []map[string]any{
			{
				"scope":      "registry",
				"resourceId": "registry",
				"actor":      "actor-a",
				"clock":      1,
				"payload":    map[string]any{"type": "createList", "listId": "list-1", "title": "Inbox"},
			},
		},
	}
	requestBody, _ := json.Marshal(body)
	pushResp := doRequest(t, mux, http.MethodPost, "/sync/push", requestBody)
	if pushResp.Code != http.StatusOK {
		t.Fatalf("push status: got %d", pushResp.Code)
	}

	waitForSSEWrite(t, sseRecorder)
	cancel()
	waitForSSEHandler(t, done)

	sseBody := sseRecorder.BodyString()
	if !strings.Contains(sseBody, "event: ops") {
		t.Fatalf("expected ops event after push, got:\n%s", sseBody)
	}
}

func TestEventsRejectsStaleDatasetGenerationKey(t *testing.T) {
	mux := newTestMux(t)
	bootstrap := fetchBootstrap(t, mux)

	resp := doRequest(t, mux, http.MethodGet, "/sync/events?datasetGenerationKey=stale-key", nil)
	if resp.Code != http.StatusConflict {
		t.Fatalf("expected 409 for stale dataset generation key, got %d", resp.Code)
	}
	var payload struct {
		DatasetGenerationKey string `json:"datasetGenerationKey"`
		Snapshot             string `json:"snapshot"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload.DatasetGenerationKey != bootstrap.DatasetGenerationKey {
		t.Fatalf("expected current dataset generation key, got %s", payload.DatasetGenerationKey)
	}
}

func TestEventStreamOutlivesTheServerTimeouts(t *testing.T) {
	mux, broadcaster := newTestMuxWithBroadcaster(t)
	server := httptest.NewUnstartedServer(session.DevUserMiddleware("user-1")(mux))
	server.Config.ReadTimeout = 50 * time.Millisecond
	server.Config.WriteTimeout = 50 * time.Millisecond
	server.Start()
	defer server.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/sync/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	waitForSSESubscriber(t, broadcaster, "user-1")

	time.Sleep(200 * time.Millisecond)
	broadcaster.Notify("user-1")
	want := ":ok\n\nevent: ops\n"
	got := make([]byte, len(want))
	if _, err := io.ReadFull(res.Body, got); err != nil || string(got) != want {
		t.Fatalf("stream = %q, %v; want %q", got, err, want)
	}
}
