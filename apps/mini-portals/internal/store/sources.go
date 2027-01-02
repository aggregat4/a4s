package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// What a source proposes.
const (
	ProposesEntries   = "entries"
	ProposesLocations = "locations"
	ProposesLinks     = "links"
	ProposesImages    = "images"
)

// Sources of entries, locations and links. Those of images are the Source
// of each.
const (
	FromWikidata = "wikidata"
	FromCommons  = "commons"
	FromSearch   = "search"
	FromFeed     = "feed"
	FromCurator  = "curator"
)

// ReviewKey names what one source proposes.
type ReviewKey struct {
	What   string // such as ProposesLinks
	Source string // such as FromSearch
}

// ReviewCount says what became of a source's proposals.
type ReviewCount struct {
	Waiting  int
	Approved int
	// Rejected includes the images removed after they were approved.
	Rejected int
}

// foundBySource turns found_by, such as `search "Tadao Ando"`, into a source.
const foundBySource = `CASE WHEN found_by LIKE 'search %' THEN 'search' WHEN found_by LIKE 'feed %' THEN 'feed' ELSE 'curator' END`

// ReviewCounts counts the proposals by what they are and their source.
func (s *Store) ReviewCounts(ctx context.Context) (map[ReviewKey]ReviewCount, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT 'entries', CASE made_by WHEN 'seed' THEN 'wikidata' WHEN 'commons' THEN 'commons' ELSE `+foundBySource+` END AS source,
			SUM(state = 'pending'), SUM(state = 'approved'), SUM(state = 'rejected')
			FROM entry_proposals GROUP BY source
		UNION ALL SELECT 'locations', 'wikidata', SUM(state = 'pending'), SUM(state = 'approved'), SUM(state = 'rejected')
			FROM location_proposals HAVING COUNT(*) > 0
		UNION ALL SELECT 'links', `+foundBySource+` AS source,
			SUM(state = 'pending'), SUM(state = 'approved'), SUM(state = 'rejected')
			FROM proposals GROUP BY source
		UNION ALL SELECT 'images', source, SUM(state = 'proposed'), SUM(state = 'approved'), 0
			FROM images GROUP BY source
		UNION ALL SELECT 'images', source, 0, 0, COUNT(*) FROM rejected_image_files GROUP BY source`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	counts := map[ReviewKey]ReviewCount{}
	for rows.Next() {
		var key ReviewKey
		var n ReviewCount
		if err := rows.Scan(&key.What, &key.Source, &n.Waiting, &n.Approved, &n.Rejected); err != nil {
			return nil, err
		}
		sum := counts[key]
		counts[key] = ReviewCount{sum.Waiting + n.Waiting, sum.Approved + n.Approved, sum.Rejected + n.Rejected}
	}
	return counts, rows.Err()
}

// LatestImageImport returns the import from a source that ended last, and
// how many still wait or are under way. It returns false when none ended.
func (s *Store) LatestImageImport(ctx context.Context, source string) (imp ImageImport, waiting int, ok bool, err error) {
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM image_imports
		WHERE source = ? AND state IN ('queued', 'working')`, source).Scan(&waiting); err != nil {
		return ImageImport{}, 0, false, err
	}
	var updated int64
	err = s.db.QueryRowContext(ctx, `
		SELECT id, entry_id, source, url, state, proposed, error, updated FROM image_imports
		WHERE source = ? AND state IN ('done', 'failed') ORDER BY updated DESC, id DESC LIMIT 1`, source).
		Scan(&imp.ID, &imp.EntryID, &imp.Source, &imp.URL, &imp.State, &imp.Proposed, &imp.Error, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return ImageImport{}, waiting, false, nil
	}
	imp.Updated = time.Unix(updated, 0).UTC()
	return imp, waiting, err == nil, err
}
