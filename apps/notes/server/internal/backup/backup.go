// Package backup writes a backup of the server (notes-spec §13) into a
// folder, for a backup job to copy off the server:
//
//	<dir>/notes.db          a consistent copy of the database
//	<dir>/export/<user>/    every user's notes as Markdown (§10), made from
//	                        that copy, as a fallback a person can read, with
//	                        the attachments they refer to in attachments/
//
// Each run replaces the previous one; the backup job keeps the history.
package backup

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/aggregat4/a4s/apps/notes/server/internal/export"
	"github.com/aggregat4/a4s/apps/notes/server/internal/store"
)

// Names in the backup folder.
const (
	Database = "notes.db"
	Export   = "export"
)

// Report says what a backup's export lacks: per user, the attachments their
// notes refer to that the server does not have.
type Report struct {
	Missing map[string][]export.Missing
}

// Run writes a backup of s into dir, which must exist.
func Run(ctx context.Context, s *store.Store, dir string) (Report, error) {
	db, exp := filepath.Join(dir, Database), filepath.Join(dir, Export)
	// What a run that stopped halfway left behind.
	for _, p := range []string{db + ".new", exp + ".new", exp + ".old"} {
		if err := os.RemoveAll(p); err != nil {
			return Report{}, err
		}
	}
	if err := s.Backup(ctx, db+".new"); err != nil {
		return Report{}, err
	}
	report, err := writeExport(ctx, db+".new", exp+".new")
	if err != nil {
		return Report{}, err
	}
	if err := os.Rename(db+".new", db); err != nil {
		return Report{}, err
	}
	if err := os.Rename(exp, exp+".old"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Report{}, err
	}
	if err := os.Rename(exp+".new", exp); err != nil {
		return Report{}, err
	}
	return report, os.RemoveAll(exp + ".old")
}

// writeExport writes the Markdown export of the backup at db into dir, one
// folder per user, with the attachments their notes refer to.
func writeExport(ctx context.Context, db, dir string) (Report, error) {
	report := Report{Missing: map[string][]export.Missing{}}
	b, err := store.OpenBackup(db)
	if err != nil {
		return report, err
	}
	defer func() { _ = b.Close() }()
	subjects, err := b.Subjects(ctx)
	if err != nil {
		return report, err
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return report, err
	}
	for _, subject := range subjects {
		notes, err := b.ExportNotes(ctx, subject)
		if err != nil {
			return report, err
		}
		files := export.Files(notes)
		lacking, err := b.MissingAttachments(ctx, subject, export.ReferencedHashes(files))
		if err != nil {
			return report, err
		}
		absent := map[string]bool{}
		for _, h := range lacking {
			absent[h] = true
		}
		attachments, missing := export.Attachments(files, func(hash string) bool { return !absent[hash] })
		if len(missing) > 0 {
			report.Missing[subject] = missing
		}
		data := func(hash string) ([]byte, error) {
			a, err := b.Attachment(ctx, subject, hash)
			return a.Data, err
		}
		if err := export.Write(filepath.Join(dir, UserFolder(subject)), files, attachments, data); err != nil {
			return report, fmt.Errorf("export %s: %w", subject, err)
		}
	}
	return report, nil
}

// UserFolder returns the folder name of a user's export: their OIDC
// subject, escaped so that it is one file name and not a hidden one.
func UserFolder(subject string) string {
	name := url.PathEscape(subject)
	if strings.HasPrefix(name, ".") {
		name = "%2E" + name[1:]
	}
	return name
}
