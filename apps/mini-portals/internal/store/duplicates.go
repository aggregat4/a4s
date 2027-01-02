package store

import (
	"context"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// NameKey is what names are compared by to find duplicates: compatible
// forms folded (full-width letters become plain ones), lower case, and
// letters and digits only, so that "Church of the Light" and "church of
// the light!" are one name.
func NameKey(name string) string {
	var b strings.Builder
	for _, r := range norm.NFKC.String(strings.ToLower(name)) {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Duplicate is a pair of entries that may be the same work: they share
// Name, as a title or another name.
type Duplicate struct {
	A, B Entry
	Name string
}

// Duplicates returns the pairs of entries in the catalog that share a name,
// leaving out those a curator found are not the same.
func (s *Store) Duplicates(ctx context.Context) ([]Duplicate, error) {
	entries, err := s.Entries(ctx)
	if err != nil {
		return nil, err
	}
	distinct := map[[2]int64]bool{}
	rows, err := s.db.QueryContext(ctx, `SELECT a, b FROM distinct_entries`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var pair [2]int64
		if err := rows.Scan(&pair[0], &pair[1]); err != nil {
			_ = rows.Close()
			return nil, err
		}
		distinct[pair] = true
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	// Each name's entries, in the order entries are listed.
	byName := map[string][]int{}
	var keys []string
	for i, e := range entries {
		seen := map[string]bool{}
		for _, name := range append([]string{e.Title}, e.Aliases...) {
			key := NameKey(name)
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			if _, ok := byName[key]; !ok {
				keys = append(keys, key)
			}
			byName[key] = append(byName[key], i)
		}
	}
	var duplicates []Duplicate
	paired := map[[2]int64]bool{}
	for _, key := range keys {
		group := byName[key]
		for x := range group {
			for y := x + 1; y < len(group); y++ {
				a, b := entries[group[x]], entries[group[y]]
				pair := [2]int64{min(a.ID, b.ID), max(a.ID, b.ID)}
				if distinct[pair] || paired[pair] {
					continue
				}
				paired[pair] = true
				duplicates = append(duplicates, Duplicate{A: a, B: b, Name: nameIn(a, key)})
			}
		}
	}
	return duplicates, nil
}

// nameIn returns the entry's name with the key, as the entry spells it.
func nameIn(e Entry, key string) string {
	for _, name := range append([]string{e.Title}, e.Aliases...) {
		if NameKey(name) == key {
			return name
		}
	}
	return ""
}

// MarkDistinct records that two entries are not the same work.
func (s *Store) MarkDistinct(ctx context.Context, a, b int64) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO distinct_entries (a, b) VALUES (?, ?) ON CONFLICT DO NOTHING`,
		min(a, b), max(a, b))
	if err != nil && strings.Contains(err.Error(), "FOREIGN KEY") {
		return ErrNotFound
	}
	return err
}

// MergeEntry makes from part of into: into takes from's links and images
// that it lacks, its names, and the locations, type, year, post and Wikidata
// item it has none of, and from's history and pending work. from is discarded as
// merged, so that its address leads to into and nothing proposes it
// again. It fails with ErrNotFound for a missing entry and ErrNotPending
// for a discarded one.
func (s *Store) MergeEntry(ctx context.Context, from, into int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, id := range []int64{from, into} {
		if err := entryDiscarded(ctx, tx, id, false); err != nil {
			return err
		}
	}
	load := func(id int64) (Entry, error) {
		e, err := scanEntry(tx.QueryRowContext(ctx, `SELECT `+entryColumns+` FROM entries WHERE id = ?`, id))
		if err != nil {
			return Entry{}, err
		}
		rows, err := tx.QueryContext(ctx, `SELECT name FROM entry_aliases WHERE entry_id = ? ORDER BY position`, id)
		if err != nil {
			return Entry{}, err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return Entry{}, err
			}
			e.Aliases = append(e.Aliases, name)
		}
		return e, rows.Err()
	}
	a, err := load(from)
	if err != nil {
		return err
	}
	b, err := load(into)
	if err != nil {
		return err
	}
	now := s.timestamp()
	aliases := append(append(b.Aliases, a.Title), a.Aliases...)
	if err := setAliases(ctx, tx, into, b.Title, aliases); err != nil {
		return err
	}
	for _, statement := range []string{
		// Links and images into has already go; the rest follow its own.
		`DELETE FROM resources WHERE entry_id = ?1 AND url IN (SELECT url FROM resources WHERE entry_id = ?2)`,
		`UPDATE resources SET entry_id = ?2,
			position = position + (SELECT COALESCE(MAX(position), 0) FROM resources WHERE entry_id = ?2)
		 WHERE entry_id = ?1`,
		`DELETE FROM images WHERE entry_id = ?1 AND sha256 IN (SELECT sha256 FROM images WHERE entry_id = ?2)`,
		`UPDATE images SET entry_id = ?2,
			position = position + (SELECT COALESCE(MAX(position), 0) FROM images WHERE entry_id = ?2)
		 WHERE entry_id = ?1`,
		// Two entries of one work may place it slightly differently, so the
		// locations are not mixed.
		`UPDATE entry_locations SET entry_id = ?2
		 WHERE entry_id = ?1 AND NOT EXISTS (SELECT 1 FROM entry_locations WHERE entry_id = ?2)`,
		// into was added once; what else happened to from is its news.
		`DELETE FROM changes WHERE entry_id = ?1 AND kind = 'entry_added'`,
		`UPDATE changes SET entry_id = ?2 WHERE entry_id = ?1`,
		`UPDATE proposals SET entry_id = ?2 WHERE entry_id = ?1`,
		`UPDATE entry_proposals SET entry_id = ?2 WHERE entry_id = ?1`,
		`UPDATE OR IGNORE location_proposals SET entry_id = ?2 WHERE entry_id = ?1`,
		`UPDATE search_runs SET entry_id = ?2 WHERE entry_id = ?1`,
		`UPDATE image_imports SET entry_id = ?2 WHERE entry_id = ?1`,
	} {
		if _, err := tx.ExecContext(ctx, statement, from, into); err != nil {
			return err
		}
	}
	wikidata := b.Wikidata
	if wikidata == "" && a.Wikidata != "" {
		// The item moves; the index allows it on one entry only.
		if _, err := tx.ExecContext(ctx, `UPDATE entries SET wikidata = NULL WHERE id = ?`, from); err != nil {
			return err
		}
		wikidata = a.Wikidata
	}
	typ, year, post := b.Type, b.Year, b.Post
	if typ == "" {
		typ = a.Type
	}
	if year == 0 {
		year = a.Year
	}
	if post == "" {
		post = a.Post
	}
	var yearValue any
	if year != 0 {
		yearValue = year
	}
	if _, err := tx.ExecContext(ctx, `UPDATE entries SET type = ?, year = ?, post = ?, wikidata = ?, updated = ? WHERE id = ?`,
		typ, yearValue, post, nullableText(wikidata), now, into); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE entries SET discarded = ?, discard_reason = ?, merged_into = ?, updated = ? WHERE id = ?`,
		now, "Merged into "+b.Title+".", into, now, from); err != nil {
		return err
	}
	return tx.Commit()
}
