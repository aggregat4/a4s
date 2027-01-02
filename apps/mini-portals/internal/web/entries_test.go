package web

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTheEntriesListShowsWhichAreVerified(t *testing.T) {
	p := newDevPortal(t)
	id := p.createEntry("Church of the Light", 1989)
	row := func() string {
		_, after, _ := strings.Cut(p.get("/curate/entries").body, ">Church of the Light</a>")
		before, _, _ := strings.Cut(after, "</tr>")
		return before
	}
	for _, verified := range []bool{true, false} {
		require.NoError(t, p.store.VerifyEntry(context.Background(), id, verified))
		assert.Equal(t, verified, strings.Contains(row(), ">Verified<"))
		assert.Equal(t, !verified, strings.Contains(row(), ">Unverified<"))
	}
}
