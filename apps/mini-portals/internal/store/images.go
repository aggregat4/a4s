package store

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/commons"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/imaging"
)

// Licence statuses. Images whose licence is open, or whose author gave
// permission, are published when they are added; the others stay private
// until a curator publishes them.
const (
	LicenceOpen       = "open"
	LicencePermission = "permission"
	LicenceUnknown    = "unknown"
	LicenceRestricted = "restricted"
)

// Licences lists the licence statuses in the order they are offered.
var Licences = []string{LicenceOpen, LicencePermission, LicenceUnknown, LicenceRestricted}

// ValidLicence tells whether s is a licence status.
func ValidLicence(s string) bool {
	for _, l := range Licences {
		if s == l {
			return true
		}
	}
	return false
}

// PublishedByDefault tells whether an image with this licence is shown to
// the public once it is added.
func PublishedByDefault(licence string) bool {
	return licence == LicenceOpen || licence == LicencePermission
}

// Image is a picture of an entry, without its bytes.
type Image struct {
	ID          int64
	EntryID     int64
	EntryTitle  string
	State       string // "proposed" or "approved"
	Alt         string
	Credit      string
	Licence     string
	LicenceName string
	LicenceURL  string
	SourceURL   string
	FileURL     string
	Published   bool
	Source      string // ImageUploaded, or the source of its import
	Width       int
	Height      int
	SmallWidth  int
	SmallHeight int
	Created     time.Time
	// DescribedBy is the model and prompt that drafted Alt while the image
	// waited for review, and DescriptionError why none could.
	DescribedBy      string
	DescriptionError string
}

// Input is what a curator set on the image.
func (i Image) Input() ImageInput {
	return ImageInput{Alt: i.Alt, Credit: i.Credit, Licence: i.Licence, LicenceName: i.LicenceName,
		LicenceURL: i.LicenceURL, SourceURL: i.SourceURL, Published: i.Published}
}

// ReviewInput is what a proposed image's form starts with: published when
// its licence allows.
func (i Image) ReviewInput() ImageInput {
	in := i.Input()
	in.Published = PublishedByDefault(i.Licence)
	return in
}

// ImageInput is what a curator sets on an image.
type ImageInput struct {
	Alt         string
	Credit      string
	Licence     string
	LicenceName string
	LicenceURL  string
	SourceURL   string
	Published   bool
}

// NewImage is an image about to be stored.
type NewImage struct {
	ImageInput
	EntryID int64
	FileURL string
	Source  string // ImageUploaded, or the source of its import
	Image   imaging.Processed
}

const imageColumns = `i.id, i.entry_id, e.title, i.state, i.alt, i.credit, i.licence, i.licence_name, i.licence_url,
	i.source_url, i.file_url, i.published, i.source, i.width, i.height, i.small_width, i.small_height, i.created,
	i.described_by, i.description_error`

func scanImage(row interface{ Scan(...any) error }) (Image, error) {
	var img Image
	var created int64
	err := row.Scan(&img.ID, &img.EntryID, &img.EntryTitle, &img.State, &img.Alt, &img.Credit, &img.Licence,
		&img.LicenceName, &img.LicenceURL, &img.SourceURL, &img.FileURL, &img.Published, &img.Source,
		&img.Width, &img.Height, &img.SmallWidth, &img.SmallHeight, &created,
		&img.DescribedBy, &img.DescriptionError)
	img.Created = time.Unix(created, 0).UTC()
	return img, err
}

// AddImage adds an approved image at the end of an entry's images, as a
// curator's upload does. It fails with ErrAlreadyKnown when the entry has
// the same picture already.
func (s *Store) AddImage(ctx context.Context, in NewImage) (int64, error) {
	return s.insertImage(ctx, in, "approved")
}

// ProposeImage stores an image for review. It is never published before
// a curator approves it.
func (s *Store) ProposeImage(ctx context.Context, in NewImage) (int64, error) {
	in.Published = false
	return s.insertImage(ctx, in, "proposed")
}

func (s *Store) insertImage(ctx context.Context, in NewImage, state string) (int64, error) {
	if !ValidLicence(in.Licence) {
		return 0, errors.New("unknown licence status " + in.Licence)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	now := s.timestamp()
	full, small, thumb := in.Image.Full, in.Image.Small, in.Image.Thumb
	res, err := tx.ExecContext(ctx, `
		INSERT INTO images (entry_id, state, position, alt, credit, licence, licence_name, licence_url, source_url,
			file_url, published, source, sha256, media_type, width, height, small_media_type, small_width,
			small_height, thumb_media_type, thumb_width, thumb_height, created, updated, data, small_data, thumb_data)
		VALUES (?, ?, (SELECT COALESCE(MAX(position), 0) + 1 FROM images WHERE entry_id = ?), ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.EntryID, state, in.EntryID, in.Alt, in.Credit, in.Licence, in.LicenceName, in.LicenceURL, in.SourceURL,
		in.FileURL, in.Published, in.Source, full.SHA256, full.MediaType, full.Width, full.Height, small.MediaType,
		small.Width, small.Height, thumb.MediaType, thumb.Width, thumb.Height, now, now, full.Data, small.Data,
		thumb.Data)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return 0, ErrAlreadyKnown
		}
		if strings.Contains(err.Error(), "FOREIGN KEY") {
			return 0, ErrNotFound
		}
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if in.Published {
		if err := recordPublished(ctx, tx, id, now); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit()
}

// recordPublished records an image's first publication as a change.
func recordPublished(ctx context.Context, tx *sql.Tx, id, now int64) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO changes (at, kind, entry_id, title, annotation, image_id)
		SELECT ?, 'image_published', entry_id, alt, credit, id FROM images WHERE id = ?
		ON CONFLICT (image_id) WHERE image_id IS NOT NULL DO NOTHING`, now, id)
	return err
}

// Image returns an image's description.
func (s *Store) Image(ctx context.Context, id int64) (Image, error) {
	img, err := scanImage(s.db.QueryRowContext(ctx,
		`SELECT `+imageColumns+` FROM images i JOIN entries e ON e.id = i.entry_id WHERE i.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Image{}, ErrNotFound
	}
	return img, err
}

// EntryImages returns an entry's approved images in their order; only the
// published ones when publishedOnly is set.
func (s *Store) EntryImages(ctx context.Context, entryID int64, publishedOnly bool) ([]Image, error) {
	query := `SELECT ` + imageColumns + ` FROM images i JOIN entries e ON e.id = i.entry_id
		WHERE i.entry_id = ? AND i.state = 'approved'`
	if publishedOnly {
		query += ` AND i.published`
	}
	return s.images(ctx, query+` ORDER BY i.position, i.id`, entryID)
}

// ProposedImages returns the images waiting for review, oldest first.
func (s *Store) ProposedImages(ctx context.Context) ([]Image, error) {
	return s.images(ctx, `SELECT `+imageColumns+` FROM images i JOIN entries e ON e.id = i.entry_id
		WHERE i.state = 'proposed' ORDER BY i.created, i.id`)
}

// ImageDescription is what a model wrote about an image.
type ImageDescription struct {
	Text          string
	Model         string
	PromptVersion string
}

// UndescribedImage returns the oldest image waiting for review that no
// model tried to describe yet, or false when there is none.
func (s *Store) UndescribedImage(ctx context.Context) (Image, bool, error) {
	images, err := s.images(ctx, `SELECT `+imageColumns+` FROM images i JOIN entries e ON e.id = i.entry_id
		WHERE i.state = 'proposed' AND i.described_by = '' AND i.description_error = ''
		ORDER BY i.created, i.id LIMIT 1`)
	if err != nil || len(images) == 0 {
		return Image{}, false, err
	}
	return images[0], true, nil
}

// DescribeImage gives a proposed image a drafted description. An image
// reviewed meanwhile keeps what the curator wrote.
func (s *Store) DescribeImage(ctx context.Context, id int64, d ImageDescription) error {
	_, err := s.db.ExecContext(ctx, `UPDATE images SET alt = ?, described_by = ? WHERE id = ? AND state = 'proposed'`,
		d.Text, d.Model+" ("+d.PromptVersion+")", id)
	return err
}

// FailImageDescription records why no description could be drafted.
func (s *Store) FailImageDescription(ctx context.Context, id int64, reason string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE images SET description_error = ? WHERE id = ?`, reason, id)
	return err
}

// ProposedImageCount counts the images waiting for review.
func (s *Store) ProposedImageCount(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM images WHERE state = 'proposed'`).Scan(&n)
	return n, err
}

func (s *Store) images(ctx context.Context, query string, args ...any) ([]Image, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var images []Image
	for rows.Next() {
		img, err := scanImage(rows)
		if err != nil {
			return nil, err
		}
		images = append(images, img)
	}
	return images, rows.Err()
}

// ImageFile is an image's bytes in one size.
type ImageFile struct {
	MediaType string
	SHA256    string
	Data      []byte
	Published bool
	Updated   time.Time
}

// ImageSize is one of the sizes an image is kept in.
type ImageSize string

const (
	SizeFull  ImageSize = ""
	SizeSmall ImageSize = "small"
	SizeThumb ImageSize = "thumb"
)

// ImageFile returns an image's bytes in one size. An image stored before
// thumbnails were made has none: ErrNotFound.
func (s *Store) ImageFile(ctx context.Context, id int64, size ImageSize) (ImageFile, error) {
	var query string
	switch size {
	case SizeFull:
		query = `SELECT media_type, sha256, published AND state = 'approved' AND (SELECT discarded FROM entries WHERE id = entry_id) IS NULL, updated, data FROM images WHERE id = ?`
	case SizeSmall:
		query = `SELECT small_media_type, sha256, published AND state = 'approved' AND (SELECT discarded FROM entries WHERE id = entry_id) IS NULL, updated, small_data FROM images WHERE id = ?`
	case SizeThumb:
		query = `SELECT thumb_media_type, sha256, published AND state = 'approved' AND (SELECT discarded FROM entries WHERE id = entry_id) IS NULL, updated, thumb_data FROM images
			WHERE id = ? AND thumb_width > 0`
	default:
		return ImageFile{}, ErrNotFound
	}
	var f ImageFile
	var updated int64
	err := s.db.QueryRowContext(ctx, query, id).Scan(&f.MediaType, &f.SHA256, &f.Published, &updated, &f.Data)
	if errors.Is(err, sql.ErrNoRows) {
		return ImageFile{}, ErrNotFound
	}
	f.Updated = time.Unix(updated, 0).UTC()
	return f, err
}

// UpdateImage changes what a curator sets on an approved image. Publishing
// it for the first time is recorded as a change.
func (s *Store) UpdateImage(ctx context.Context, id int64, in ImageInput) error {
	return s.setImage(ctx, id, 0, in, "approved")
}

// ApproveImage makes a proposed image one of an entry's images, at the end,
// with what the curator set.
func (s *Store) ApproveImage(ctx context.Context, id, entryID int64, in ImageInput) error {
	return s.setImage(ctx, id, entryID, in, "proposed")
}

func (s *Store) setImage(ctx context.Context, id, entryID int64, in ImageInput, from string) error {
	if !ValidLicence(in.Licence) {
		return errors.New("unknown licence status " + in.Licence)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var state string
	var current int64
	err = tx.QueryRowContext(ctx, `SELECT state, entry_id FROM images WHERE id = ?`, id).Scan(&state, &current)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if state != from {
		if from == "proposed" {
			return ErrNotPending
		}
		return ErrNotFound
	}
	now := s.timestamp()
	if from == "proposed" {
		if entryID == 0 {
			entryID = current
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE images SET state = 'approved', entry_id = ?,
				position = (SELECT COALESCE(MAX(position), 0) + 1 FROM images WHERE entry_id = ? AND state = 'approved')
			WHERE id = ?`, entryID, entryID, id)
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return ErrAlreadyKnown
			}
			if strings.Contains(err.Error(), "FOREIGN KEY") {
				return ErrNotFound
			}
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE images SET alt = ?, credit = ?, licence = ?, licence_name = ?, licence_url = ?, source_url = ?,
			published = ?, updated = ?
		WHERE id = ?`,
		in.Alt, in.Credit, in.Licence, in.LicenceName, in.LicenceURL, in.SourceURL, in.Published, now, id); err != nil {
		return err
	}
	if in.Published {
		if err := recordPublished(ctx, tx, id, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RejectImage throws a proposed image away, and remembers its file so that
// it is not proposed again.
func (s *Store) RejectImage(ctx context.Context, id int64) error {
	return s.removeImage(ctx, id, "proposed")
}

// DeleteImage removes an approved image, and remembers its file so that it
// is not proposed again.
func (s *Store) DeleteImage(ctx context.Context, id int64) error {
	return s.removeImage(ctx, id, "approved")
}

func (s *Store) removeImage(ctx context.Context, id int64, from string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var state, fileURL, source string
	err = tx.QueryRowContext(ctx, `SELECT state, file_url, source FROM images WHERE id = ?`, id).Scan(&state, &fileURL, &source)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if state != from {
		if from == "proposed" {
			return ErrNotPending
		}
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM images WHERE id = ?`, id); err != nil {
		return err
	}
	if fileURL != "" {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO rejected_image_files (url, source, rejected) VALUES (?, ?, ?) ON CONFLICT (url) DO NOTHING`,
			fileURL, source, s.timestamp()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MoveImage swaps an approved image with its neighbour.
func (s *Store) MoveImage(ctx context.Context, id int64, up bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var entryID, position int64
	err = tx.QueryRowContext(ctx,
		`SELECT entry_id, position FROM images WHERE id = ? AND state = 'approved'`, id).Scan(&entryID, &position)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	query := `SELECT id, position FROM images WHERE entry_id = ? AND state = 'approved' AND position > ?
		ORDER BY position LIMIT 1`
	if up {
		query = `SELECT id, position FROM images WHERE entry_id = ? AND state = 'approved' AND position < ?
			ORDER BY position DESC LIMIT 1`
	}
	var otherID, otherPosition int64
	err = tx.QueryRowContext(ctx, query, entryID, position).Scan(&otherID, &otherPosition)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE images SET position = ? WHERE id = ?`, otherPosition, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE images SET position = ? WHERE id = ?`, position, otherID); err != nil {
		return err
	}
	return tx.Commit()
}

// KnownImageFile tells whether a file was rejected or removed before, or
// is already an image of the entry.
func (s *Store) KnownImageFile(ctx context.Context, entryID int64, fileURL string) (bool, error) {
	var known bool
	err := s.db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM rejected_image_files WHERE url = ?)
		    OR EXISTS (SELECT 1 FROM images WHERE entry_id = ? AND file_url = ?)`,
		fileURL, entryID, fileURL).Scan(&known)
	return known, err
}

// Where an image comes from: a curator's upload, or an import, by where it
// looks.
const (
	ImageUploaded   = "upload"
	ImportAddress   = "address"
	ImportOpenverse = "openverse"
	ImportCommons   = "commons" // a category on Wikimedia Commons
)

// ImageImport is a request to look for images at an address, or with
// Openverse, when URL is the search on its site.
type ImageImport struct {
	ID       int64
	EntryID  int64
	Source   string // such as ImportAddress
	URL      string
	State    string // "queued", "working", "done" or "failed"
	Proposed int
	Error    string
	Updated  time.Time
}

// QueueImageImport asks for images at url to be proposed for an entry. It
// fails with ErrAlreadyKnown while the same address waits for that entry.
func (s *Store) QueueImageImport(ctx context.Context, entryID int64, url string) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var busy bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM image_imports
		WHERE entry_id = ? AND url = ? AND state IN ('queued', 'working'))`, entryID, url).Scan(&busy); err != nil {
		return 0, err
	}
	if busy {
		return 0, ErrAlreadyKnown
	}
	id, err := queueImageImport(ctx, tx, entryID, url, s.timestamp())
	if err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

func queueImageImport(ctx context.Context, tx *sql.Tx, entryID int64, url string, now int64) (int64, error) {
	source := ImportAddress
	if _, ok := commons.CategoryName(url); ok {
		source = ImportCommons
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO image_imports (entry_id, source, url, state, created, updated) VALUES (?, ?, ?, 'queued', ?, ?)`,
		entryID, source, url, now, now)
	if err != nil {
		if strings.Contains(err.Error(), "FOREIGN KEY") {
			return 0, ErrNotFound
		}
		return 0, err
	}
	return res.LastInsertId()
}

// QueueOpenImages asks for openly licensed pictures of an entry to be
// searched for. It fails with ErrAlreadyKnown while such a search waits.
func (s *Store) QueueOpenImages(ctx context.Context, entryID int64) error {
	if _, err := s.Entry(ctx, entryID); err != nil {
		return err
	}
	n, err := s.queueOpenImages(ctx, `e.id = ?`, entryID)
	if err == nil && n == 0 {
		return ErrAlreadyKnown
	}
	return err
}

// QueueOpenImagesForBare does as QueueOpenImages for every entry in the
// catalog that has no image and none waiting for review. It returns how many
// searches it queued.
func (s *Store) QueueOpenImagesForBare(ctx context.Context) (int, error) {
	return s.queueOpenImages(ctx, `e.discarded IS NULL AND NOT EXISTS (SELECT 1 FROM images WHERE entry_id = e.id)`)
}

func (s *Store) queueOpenImages(ctx context.Context, where string, args ...any) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, `SELECT e.id, e.title FROM entries e WHERE `+where+`
		AND NOT EXISTS (SELECT 1 FROM image_imports
			WHERE entry_id = e.id AND source = 'openverse' AND state IN ('queued', 'working'))
		ORDER BY e.id`, args...)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()
	var entries []Entry
	for rows.Next() {
		var e Entry
		if err := rows.Scan(&e.ID, &e.Title); err != nil {
			return 0, err
		}
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	now := s.timestamp()
	for _, e := range entries {
		search := "https://openverse.org/search/image?" + url.Values{"q": {e.Title}}.Encode()
		if _, err := tx.ExecContext(ctx, `INSERT INTO image_imports (entry_id, source, url, state, created, updated)
			VALUES (?, 'openverse', ?, 'queued', ?, ?)`, e.ID, search, now, now); err != nil {
			return 0, err
		}
	}
	return len(entries), tx.Commit()
}

// OpenImageSearches counts the searches for openly licensed pictures that
// wait or are under way.
func (s *Store) OpenImageSearches(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM image_imports
		WHERE source = 'openverse' AND state IN ('queued', 'working')`).Scan(&n)
	return n, err
}

// ClaimImageImport marks the oldest queued import as under way. It returns
// false when none is queued.
func (s *Store) ClaimImageImport(ctx context.Context) (ImageImport, bool, error) {
	var imp ImageImport
	var updated int64
	err := s.db.QueryRowContext(ctx, `
		UPDATE image_imports SET state = 'working', updated = ?
		WHERE id = (SELECT id FROM image_imports WHERE state = 'queued' ORDER BY id LIMIT 1)
		RETURNING id, entry_id, source, url, state, proposed, error, updated`, s.timestamp()).
		Scan(&imp.ID, &imp.EntryID, &imp.Source, &imp.URL, &imp.State, &imp.Proposed, &imp.Error, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return ImageImport{}, false, nil
	}
	imp.Updated = time.Unix(updated, 0).UTC()
	return imp, err == nil, err
}

// FinishImageImport records how many images an import proposed, and why
// some were skipped, if they were.
func (s *Store) FinishImageImport(ctx context.Context, id int64, proposed int, note string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE image_imports SET state = 'done', proposed = ?, error = ?, updated = ? WHERE id = ?`,
		proposed, note, s.timestamp(), id)
	if err != nil {
		return err
	}
	return requireOneRow(res)
}

// FailImageImport records why an import failed.
func (s *Store) FailImageImport(ctx context.Context, id int64, reason string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE image_imports SET state = 'failed', error = ?, updated = ? WHERE id = ?`,
		reason, s.timestamp(), id)
	if err != nil {
		return err
	}
	return requireOneRow(res)
}

// ImageImports returns an entry's latest imports, newest first.
func (s *Store) ImageImports(ctx context.Context, entryID int64, limit int) ([]ImageImport, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, entry_id, source, url, state, proposed, error, updated FROM image_imports
		WHERE entry_id = ? ORDER BY id DESC LIMIT ?`, entryID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var imports []ImageImport
	for rows.Next() {
		var imp ImageImport
		var updated int64
		if err := rows.Scan(&imp.ID, &imp.EntryID, &imp.Source, &imp.URL, &imp.State, &imp.Proposed, &imp.Error, &updated); err != nil {
			return nil, err
		}
		imp.Updated = time.Unix(updated, 0).UTC()
		imports = append(imports, imp)
	}
	return imports, rows.Err()
}

// Thumbnail is the thumbnail an entry is shown with in lists.
type Thumbnail struct {
	ImageID int64
	Width   int
	Height  int
}

// EntryThumbnails returns each entry's first published image that has a
// thumbnail, by entry.
func (s *Store) EntryThumbnails(ctx context.Context) (map[int64]*Thumbnail, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT entry_id, id, thumb_width, thumb_height FROM (
			SELECT entry_id, id, thumb_width, thumb_height,
				ROW_NUMBER() OVER (PARTITION BY entry_id ORDER BY position, id) AS n
			FROM images WHERE state = 'approved' AND published AND thumb_width > 0)
		WHERE n = 1`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	thumbs := map[int64]*Thumbnail{}
	for rows.Next() {
		var entryID int64
		var t Thumbnail
		if err := rows.Scan(&entryID, &t.ImageID, &t.Width, &t.Height); err != nil {
			return nil, err
		}
		thumbs[entryID] = &t
	}
	return thumbs, rows.Err()
}
