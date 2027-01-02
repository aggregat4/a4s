package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aggregat4/a4s/pkg/migrations"
	"github.com/aggregat4/a4s/pkg/sqlite"
)

func TestImagesFromBeforeSourcesWereRecordedKeepTheirOrigin(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, migrations.MigrateSchema(db, schema[:22]))
	_, err = db.Exec(`
		INSERT INTO entries (id, title, slug, created, updated) VALUES (1, 'Row House', 'row-house', 0, 0);
		INSERT INTO images (entry_id, state, licence, made_by, sha256, media_type, width, height, small_media_type,
			small_width, small_height, created, updated, data, small_data) VALUES
			(1, 'approved', 'open', 'curator', 'a', '', 1, 1, '', 1, 1, 0, 0, '', ''),
			(1, 'proposed', 'open', 'import', 'b', '', 1, 1, '', 1, 1, 0, 0, '', '');
		INSERT INTO rejected_image_files (url, rejected) VALUES ('https://example.org/a.jpg', 0)`)
	require.NoError(t, err)

	require.NoError(t, migrations.MigrateSchema(db, schema))
	counts, err := (&Store{db: db}).ReviewCounts(t.Context())
	require.NoError(t, err)
	assert.Equal(t, map[ReviewKey]ReviewCount{
		{ProposesImages, ImageUploaded}: {Approved: 1},
		{ProposesImages, ImportAddress}: {Waiting: 1, Rejected: 1},
	}, counts)
}
