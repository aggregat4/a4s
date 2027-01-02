package submit

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/config"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/imageimport"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

func TestTheWorkerWorksEachQueueEmptyAndWakesForMore(t *testing.T) {
	db, err := store.Open(":memory:", nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	// Without Openverse settings these imports fail at once, and need no
	// network.
	wake := make(chan struct{}, 1)
	worker := &Worker{Store: db, Images: imageimport.New(db, nil, config.Images{}, nil), Wake: wake}
	queue := func(titles ...string) {
		for _, title := range titles {
			id, err := db.CreateEntry(t.Context(), store.EntryInput{Title: title})
			require.NoError(t, err)
			require.NoError(t, db.QueueOpenImages(t.Context(), id))
		}
	}
	idle := func() bool {
		n, err := db.OpenImageSearches(t.Context())
		return err == nil && n == 0
	}

	queue("Koshino House", "Manabe House")
	_, err = db.QueueSeed(t.Context(), store.SeedWorks)
	require.NoError(t, err)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()
	require.Eventually(t, idle, 5*time.Second, 5*time.Millisecond)

	queue("Row House")
	wake <- struct{}{}
	require.Eventually(t, idle, 5*time.Second, 5*time.Millisecond)
	stop()
	assert.NoError(t, <-done)
}
