package domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestProgress(t *testing.T) {
	for _, c := range []struct{ length, position, percent, left int }{
		{0, 0, 0, 1000}, // not examined yet
		{6000, 0, 0, 1000},
		{6000, 1500, 25, 750},
		{6000, 6000, 100, 0},
		{6000, 9000, 100, 0},
	} {
		a := Article{Words: 1000, Length: c.length, Position: c.position}
		assert.Equal(t, c.percent, a.Percent(), c)
		assert.Equal(t, c.left, a.WordsLeft(), c)
	}
}
