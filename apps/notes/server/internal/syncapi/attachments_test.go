package syncapi

import (
	"bytes"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/aggregat4/a4s/apps/notes/server/internal/rga"
	"github.com/aggregat4/a4s/apps/notes/server/internal/store"
	"github.com/aggregat4/a4s/pkg/auth/session"
)

// upload sends an attachment as user and returns the status.
func (s server) upload(user, hash, contentType string, data []byte) int {
	s.t.Helper()
	req, err := http.NewRequest(http.MethodPut, s.URL+"/attachments/"+hash, bytes.NewReader(data))
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	if user != "" {
		req.AddCookie(&http.Cookie{Name: session.DevUserCookie, Value: user})
	}
	res, err := s.Client().Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

// download fetches an attachment as user.
func (s server) download(user, hash string, header http.Header) (*http.Response, []byte) {
	s.t.Helper()
	req, err := http.NewRequest(http.MethodGet, s.URL+"/attachments/"+hash, nil)
	if err != nil {
		s.t.Fatal(err)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	if user != "" {
		req.AddCookie(&http.Cookie{Name: session.DevUserCookie, Value: user})
	}
	res, err := s.Client().Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close()
	var body bytes.Buffer
	_, _ = body.ReadFrom(res.Body)
	return res, body.Bytes()
}

func (s server) missing(user string, hashes ...string) []string {
	s.t.Helper()
	var resp MissingResponse
	if status := s.do(user, http.MethodPost, "/attachments/missing", MissingRequest{Hashes: hashes}, &resp); status != http.StatusOK {
		s.t.Fatalf("missing: %d", status)
	}
	return resp.Missing
}

var photo = []byte("\x89PNG\r\n\x1a\n a photo of the garden")

func TestAnAttachmentIsStoredByItsHashAndServedToItsOwner(t *testing.T) {
	s := newServer(t)
	hash := store.Hash(photo)
	if got := s.missing("ann", hash); len(got) != 1 || got[0] != hash {
		t.Fatalf("missing before upload = %v", got)
	}
	if status := s.upload("ann", hash, "image/png", photo); status != http.StatusNoContent {
		t.Fatalf("upload = %d", status)
	}
	// Uploading it again is harmless.
	if status := s.upload("ann", hash, "image/png", photo); status != http.StatusNoContent {
		t.Fatalf("second upload = %d", status)
	}
	if got := s.missing("ann", hash, hash); len(got) != 0 {
		t.Fatalf("missing after upload = %v", got)
	}

	res, body := s.download("ann", hash, nil)
	if res.StatusCode != http.StatusOK || !bytes.Equal(body, photo) {
		t.Fatalf("download = %d, %q", res.StatusCode, body)
	}
	for header, want := range map[string]string{
		"Content-Type":            "image/png",
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "default-src 'none'; sandbox",
		"Cache-Control":           "private, max-age=31536000, immutable",
		"Content-Disposition":     "",
	} {
		if got := res.Header.Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
	res, _ = s.download("ann", hash, http.Header{"If-None-Match": {`"` + hash + `"`}})
	if res.StatusCode != http.StatusNotModified {
		t.Errorf("download of an unchanged attachment = %d, want 304", res.StatusCode)
	}

	// Another user has none of it.
	if res, _ := s.download("bob", hash, nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("another user's download = %d, want 404", res.StatusCode)
	}
	if got := s.missing("bob", hash); len(got) != 1 {
		t.Errorf("another user's missing = %v", got)
	}
}

func TestAnUploadedPageOrScriptIsServedAsADownloadThatRunsNothing(t *testing.T) {
	s := newServer(t)
	for _, upload := range []struct{ contentType, body string }{
		{"text/html", "<script>alert(1)</script>"},
		{"image/svg+xml", `<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`},
		{"", "no type given"},
	} {
		data := []byte(upload.body)
		hash := store.Hash(data)
		if status := s.upload("ann", hash, upload.contentType, data); status != http.StatusNoContent {
			t.Fatalf("upload %q = %d", upload.contentType, status)
		}
		res, _ := s.download("ann", hash, nil)
		if got := res.Header.Get("Content-Disposition"); got != "attachment" {
			t.Errorf("%q: Content-Disposition = %q, want attachment", upload.contentType, got)
		}
		if got := res.Header.Get("Content-Security-Policy"); !strings.Contains(got, "sandbox") {
			t.Errorf("%q: Content-Security-Policy = %q", upload.contentType, got)
		}
	}
}

func TestAnAttachmentThatDoesNotMatchItsHashIsRefused(t *testing.T) {
	s := newServer(t)
	hash := store.Hash(photo)
	if status := s.upload("ann", hash, "image/png", []byte("something else")); status != http.StatusBadRequest {
		t.Fatalf("mismatched upload = %d, want 400", status)
	}
	if got := s.missing("ann", hash); len(got) != 1 {
		t.Errorf("a refused upload was stored")
	}
	if status := s.upload("ann", "not-a-hash", "image/png", photo); status != http.StatusBadRequest {
		t.Errorf("upload under a name that is not a hash = %d, want 400", status)
	}
	if status := s.do("ann", http.MethodPost, "/attachments/missing", MissingRequest{Hashes: []string{"../x"}}, nil); status != http.StatusBadRequest {
		t.Errorf("missing check with a name that is not a hash = %d, want 400", status)
	}
}

func TestAnAttachmentOverTheLimitIsRefused(t *testing.T) {
	s := newServer(t)
	data := make([]byte, MaxAttachmentBytes+1)
	if status := s.upload("ann", store.Hash(data), "image/jpeg", data); status != http.StatusRequestEntityTooLarge {
		t.Fatalf("upload over the limit = %d, want 413", status)
	}
	data = data[:MaxAttachmentBytes]
	if status := s.upload("ann", store.Hash(data), "image/jpeg", data); status != http.StatusNoContent {
		t.Fatalf("upload at the limit = %d, want 204", status)
	}
}

func TestAttachmentsNeedASignedInUser(t *testing.T) {
	s := newServer(t)
	hash := store.Hash(photo)
	if status := s.upload("", hash, "image/png", photo); status != http.StatusUnauthorized {
		t.Errorf("signed-out upload = %d", status)
	}
	if res, _ := s.download("", hash, nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("signed-out download = %d", res.StatusCode)
	}
	if status := s.do("", http.MethodPost, "/attachments/missing", MissingRequest{}, nil); status != http.StatusUnauthorized {
		t.Errorf("signed-out missing check = %d", status)
	}
}

func TestASimulatedRestoreLosesTheAttachmentsThatCameAfterItsBackup(t *testing.T) {
	s := newServer(t)
	before, after := []byte("before the backup"), []byte("after the backup")
	s.upload("ann", store.Hash(before), "image/png", before)
	if status, _ := s.push("ann", newNote(t, "a1", "Garden")...); status != http.StatusOK {
		t.Fatalf("push = %d", status)
	}
	keep := s.pull("ann", 0).Latest
	later := rga.NewDocument("a2").Insert(rga.RootID(), "Later")
	if status, _ := s.push("ann", envelope(t, "note", noteID, later, "a2", later.Lamport)); status != http.StatusOK {
		t.Fatalf("push = %d", status)
	}
	s.upload("ann", store.Hash(after), "image/png", after)

	if status := s.do("ann", http.MethodPost, "/dev/restore?keep="+strconv.FormatInt(keep, 10), nil, nil); status != http.StatusNoContent {
		t.Fatalf("restore = %d", status)
	}
	got := s.missing("ann", store.Hash(before), store.Hash(after))
	if len(got) != 1 || got[0] != store.Hash(after) {
		t.Fatalf("missing after the restore = %v, want only the later attachment", got)
	}
}
