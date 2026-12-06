package syncapi

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"regexp"
	"strings"
	"testing"

	"github.com/aggregat4/a4s/apps/notes/server/internal/registry"
	"github.com/aggregat4/a4s/apps/notes/server/internal/rga"
	"github.com/aggregat4/a4s/apps/notes/server/internal/store"
	"github.com/aggregat4/a4s/pkg/auth/session"
)

type upload struct{ name, contentType, data string }

// shareForm sends what the iOS Shortcut sends: a form, with the token as
// its only credential.
func (s server) shareForm(token string, fields map[string]string, files ...upload) (int, string, http.Header) {
	s.t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for name, value := range fields {
		if err := form.WriteField(name, value); err != nil {
			s.t.Fatal(err)
		}
	}
	for _, f := range files {
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", `form-data; name="files"; filename="`+f.name+`"`)
		h.Set("Content-Type", f.contentType)
		part, err := form.CreatePart(h)
		if err != nil {
			s.t.Fatal(err)
		}
		_, _ = io.WriteString(part, f.data)
	}
	_ = form.Close()
	req, err := http.NewRequest(http.MethodPost, s.URL+"/api/share", &body)
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := s.Client().Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close()
	answer, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(answer), res.Header
}

func (s server) newShareToken(user, label, timeZone string) CreateShareTokenResponse {
	s.t.Helper()
	var created CreateShareTokenResponse
	if status := s.do(user, http.MethodPost, "/api/share-tokens", CreateShareTokenRequest{Label: label, TimeZone: timeZone}, &created); status != http.StatusCreated {
		s.t.Fatalf("create share token: %d", status)
	}
	return created
}

func (s server) shareTokens(user string) []ShareTokenJSON {
	s.t.Helper()
	var list ShareTokensResponse
	if status := s.do(user, http.MethodGet, "/api/share-tokens", nil, &list); status != http.StatusOK {
		s.t.Fatalf("list share tokens: %d", status)
	}
	return list.Tokens
}

// sharedNotes returns the user's notes, by id, with their text and metadata.
func (s server) sharedNotes(user string) map[string]struct {
	Text     string
	Metadata registry.Metadata
} {
	s.t.Helper()
	snap := s.bootstrap(user, "")
	notes := map[string]struct {
		Text     string
		Metadata registry.Metadata
	}{}
	if snap.Registry == nil {
		return notes
	}
	var state registry.State
	if err := json.Unmarshal(snap.Registry, &state); err != nil {
		s.t.Fatal(err)
	}
	r, err := registry.LoadState("reader", state)
	if err != nil {
		s.t.Fatal(err)
	}
	for _, n := range snap.Notes {
		doc, err := rga.LoadState("reader", mustState(s.t, n.State))
		if err != nil {
			s.t.Fatal(err)
		}
		note, _ := r.Note(n.NoteID)
		notes[n.NoteID] = struct {
			Text     string
			Metadata registry.Metadata
		}{doc.VisibleText(), *note.Metadata}
	}
	return notes
}

func TestASharedItemBecomesANoteOfTheTokensUser(t *testing.T) {
	s := newServer(t)
	created := s.newShareToken("ann", "iPhone", "Europe/Brussels")
	if !strings.HasPrefix(created.Token, "a4n_") || created.Label != "iPhone" || created.TimeZone != "Europe/Brussels" {
		t.Fatalf("created %+v", created)
	}
	photo := "png bytes"
	big := strings.Repeat("x", MaxAttachmentBytes+1)
	status, answer, _ := s.shareForm(created.Token, map[string]string{
		"comment":   "For the trip",
		"title":     "Tides",
		"text":      "Tide table https://example.org/tides",
		"url":       "https://example.org/tides",
		"createdAt": "2026-11-25T08:14:00Z",
	},
		upload{"IMG_1.png", "image/png", photo},
		upload{"Tides [2026].pdf", "application/pdf", "%PDF-1.4"},
		// The Shortcut sends its input as a file too.
		upload{"Text.txt", "text/plain", "Tide table https://example.org/tides\n"},
		upload{"Huge.mov", "video/quicktime", big},
	)
	if status != http.StatusCreated || answer != "Saved to Notes." {
		t.Fatalf("share = %d %q", status, answer)
	}

	notes := s.sharedNotes("ann")
	if len(notes) != 1 {
		t.Fatalf("%d notes, want 1", len(notes))
	}
	for id, n := range notes {
		if !noteIDPattern.MatchString(id) {
			t.Errorf("note id %q", id)
		}
		want := regexp.MustCompile(`^For the trip\nTides\nTide table https://example\.org/tides\n` +
			`!\[IMG_1\]\(attachments/` + store.Hash([]byte(photo)) + `\.png\)\n` +
			`\[Tides 2026\.pdf\]\(attachments/[0-9a-f]{64}\.pdf\)\n` +
			`Huge\.mov was not added: it is larger than 16 MB\.$`)
		if !want.MatchString(n.Text) {
			t.Errorf("text = %q", n.Text)
		}
		m := n.Metadata
		if m.CreatedAt != "2026-11-25T09:14:00+01:00" || m.TimeZone != "Europe/Brussels" || m.Device != "iPhone" || m.Source != "share" || m.Context != "share" {
			t.Errorf("metadata = %+v", m)
		}
	}
	if res, data := s.download("ann", store.Hash([]byte(photo)), nil); res.StatusCode != http.StatusOK || string(data) != photo {
		t.Errorf("the photo is %d %q", res.StatusCode, data)
	}
	if got := s.missing("ann", store.Hash([]byte("%PDF-1.4")), store.Hash([]byte("Tide table https://example.org/tides\n"))); len(got) != 1 {
		t.Errorf("missing %v, want only the text file the note does not refer to", got)
	}
	if tokens := s.shareTokens("ann"); len(tokens) != 1 || tokens[0].LastUsedAt == "" {
		t.Errorf("tokens = %+v, want one that was used", tokens)
	}
	if len(s.sharedNotes("bob")) != 0 {
		t.Error("bob has ann's note")
	}

	// Another share is another note, after the first in the registry's order.
	if status, _, _ := s.shareForm(created.Token, map[string]string{"text": "Second"}); status != http.StatusCreated {
		t.Fatalf("second share = %d", status)
	}
	if len(s.sharedNotes("ann")) != 2 {
		t.Error("the second share did not make a note")
	}
	var lamports []int64
	for _, op := range s.pull("ann", 0).Ops {
		if op.Scope == store.ScopeRegistry {
			lamports = append(lamports, op.Clock)
		}
	}
	if len(lamports) != 2 || lamports[1] <= lamports[0] {
		t.Errorf("createNote clocks %v, want rising", lamports)
	}
}

func TestASharedNoteWithoutATimeIsCreatedWhenTheServerReceivedIt(t *testing.T) {
	s := newServer(t)
	token := s.newShareToken("ann", "iPad", "America/New_York").Token
	if status, _, _ := s.shareForm(token, map[string]string{"url": "https://example.org"}); status != http.StatusCreated {
		t.Fatalf("share = %d", status)
	}
	for _, n := range s.sharedNotes("ann") {
		if n.Text != "https://example.org" || !regexp.MustCompile(`-0[45]:00$`).MatchString(n.Metadata.CreatedAt) {
			t.Errorf("note %q created %s, want New York time", n.Text, n.Metadata.CreatedAt)
		}
	}
}

func TestASharesTokenIsItsOnlyCredential(t *testing.T) {
	s := newServer(t)
	token := s.newShareToken("ann", "iPhone", "UTC").Token
	text := map[string]string{"text": "hello"}
	if status, answer, h := s.shareForm("", text); status != http.StatusUnauthorized || h.Get("WWW-Authenticate") == "" || !strings.Contains(answer, "Settings") {
		t.Errorf("without a token = %d %q", status, answer)
	}
	if status, _, _ := s.shareForm(token+"x", text); status != http.StatusUnauthorized {
		t.Errorf("with a wrong token = %d", status)
	}
	// The sign-in cookie is not a share's credential.
	req, _ := http.NewRequest(http.MethodPost, s.URL+"/api/share", strings.NewReader("text=hello"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: session.DevUserCookie, Value: "ann"})
	if res, err := s.Client().Do(req); err != nil || res.StatusCode != http.StatusUnauthorized {
		t.Errorf("signed in, without a token = %v %v", res.StatusCode, err)
	}
	// A plain form works as well as a multipart one.
	req, _ = http.NewRequest(http.MethodPost, s.URL+"/api/share", strings.NewReader("text=hello"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Bearer "+token)
	if res, err := s.Client().Do(req); err != nil || res.StatusCode != http.StatusCreated {
		t.Errorf("a plain form = %v %v", res.StatusCode, err)
	}
	if len(s.sharedNotes("ann")) != 1 {
		t.Error("want the one note the token made")
	}
}

func TestARevokedShareTokenNoLongerShares(t *testing.T) {
	s := newServer(t)
	kept := s.newShareToken("ann", "iPad", "UTC")
	revoked := s.newShareToken("ann", "iPhone", "UTC")
	if status := s.do("bob", http.MethodDelete, "/api/share-tokens/"+revoked.ID, nil, nil); status != http.StatusNotFound {
		t.Errorf("bob revoking ann's token = %d, want 404", status)
	}
	if status := s.do("ann", http.MethodDelete, "/api/share-tokens/"+revoked.ID, nil, nil); status != http.StatusNoContent {
		t.Fatalf("revoke = %d", status)
	}
	if status, _, _ := s.shareForm(revoked.Token, map[string]string{"text": "hello"}); status != http.StatusUnauthorized {
		t.Errorf("a revoked token shares: %d", status)
	}
	if status, _, _ := s.shareForm(kept.Token, map[string]string{"text": "hello"}); status != http.StatusCreated {
		t.Errorf("the other token = %d", status)
	}
	tokens := s.shareTokens("ann")
	if len(tokens) != 1 || tokens[0].ID != kept.ID {
		t.Errorf("tokens = %+v, want only the kept one", tokens)
	}
	if status := s.do("ann", http.MethodDelete, "/api/share-tokens/"+revoked.ID, nil, nil); status != http.StatusNotFound {
		t.Errorf("revoking again = %d, want 404", status)
	}
}

func TestShareTokensAreMadeBySignedInUsersWithALabelAndATimeZone(t *testing.T) {
	s := newServer(t)
	if status := s.do("", http.MethodGet, "/api/share-tokens", nil, nil); status != http.StatusUnauthorized {
		t.Errorf("signed-out list = %d", status)
	}
	if status := s.do("", http.MethodPost, "/api/share-tokens", CreateShareTokenRequest{Label: "iPhone", TimeZone: "UTC"}, nil); status != http.StatusUnauthorized {
		t.Errorf("signed-out create = %d", status)
	}
	for _, req := range []CreateShareTokenRequest{
		{Label: " ", TimeZone: "UTC"},
		{Label: strings.Repeat("a", 65), TimeZone: "UTC"},
		{Label: "iPhone", TimeZone: ""},
		{Label: "iPhone", TimeZone: "Local"},
		{Label: "iPhone", TimeZone: "Mars/Olympus"},
	} {
		if status := s.do("ann", http.MethodPost, "/api/share-tokens", req, nil); status != http.StatusBadRequest {
			t.Errorf("%+v = %d, want 400", req, status)
		}
	}
	if tokens := s.shareTokens("ann"); len(tokens) != 0 {
		t.Errorf("tokens = %+v", tokens)
	}
}

func TestAnEmptyOrOversizedShareIsRefused(t *testing.T) {
	s := newServer(t)
	token := s.newShareToken("ann", "iPhone", "UTC").Token
	if status, answer, _ := s.shareForm(token, map[string]string{"comment": " ", "text": ""}); status != http.StatusBadRequest || answer != "Nothing was shared." {
		t.Errorf("empty share = %d %q", status, answer)
	}
	if status, _, _ := s.shareForm(token, map[string]string{"text": "x", "createdAt": "yesterday"}); status != http.StatusBadRequest {
		t.Errorf("a share with a bad time = %d", status)
	}
	huge := strings.Repeat("x", MaxAttachmentBytes)
	files := []upload{{"a.bin", "application/octet-stream", huge}, {"b.bin", "application/octet-stream", huge}, {"c.bin", "application/octet-stream", huge}, {"d.bin", "application/octet-stream", huge}}
	if status, answer, _ := s.shareForm(token, map[string]string{"text": "x"}, files...); status != http.StatusRequestEntityTooLarge || !strings.Contains(answer, "64 MB") {
		t.Errorf("a share over the limit = %d %q", status, answer)
	}
	if len(s.sharedNotes("ann")) != 0 {
		t.Error("a refused share made a note")
	}
}
