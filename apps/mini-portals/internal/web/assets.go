package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
)

type asset struct {
	body        []byte
	etag        string
	contentType string
}

// assets are files read once at start, so every response has a strong ETag
// and an unchanged file is answered with 304 Not Modified.
type assets map[string]asset

func loadAssets(fsys fs.FS) (assets, error) {
	loaded := assets{}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		body, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		contentType := mime.TypeByExtension(path.Ext(p))
		if contentType == "" {
			contentType = http.DetectContentType(body)
		}
		loaded[p] = asset{body: body, etag: `"` + hex.EncodeToString(sum[:16]) + `"`, contentType: contentType}
		return nil
	})
	return loaded, err
}

// serve answers GET {prefix}{path...} from the assets. The browser cache
// revalidates, so a new release or theme is picked up at once.
func (a assets) serve(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("path")
	file, ok := a[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Cache-Control", "no-cache")
	h.Set("Content-Type", file.contentType)
	h.Set("ETag", file.etag)
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(file.body))
}
