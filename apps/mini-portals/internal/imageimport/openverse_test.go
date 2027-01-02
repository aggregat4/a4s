package imageimport

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/openverse"
)

func TestNamesToSearchForComeInBothScripts(t *testing.T) {
	names := []string{"Ryūō Station", "CO44", "Ryuo Station", "Ryuo Railway Station", "竜王駅", "竜王の駅"}
	assert.Equal(t, []string{"Ryūō Station", "竜王駅", "Ryuo Railway Station"}, searchNames(names, 3),
		"a name too short or the same but for accents is left out")
	assert.Equal(t, []string{"竜王駅", "Ryuo Station"}, searchNames([]string{"竜王駅", "Ryuo Station"}, 3))
}

func TestPicturesAreMatchedByTitleOrTag(t *testing.T) {
	names := []string{"Hyōgo Museum", "CO44", "風の教会"}
	for title, want := range map[string]bool{
		"HYOGO MUSEUM, stairs":                true,
		"<div class='fn'> Hyogo Museum</div>": true,
		"六甲の風の教会 (1986)":                      true,
		"Bus CO44":                            false,
		"Museum in Hyogo":                     false,
	} {
		assert.Equal(t, want, mentions(openverse.Picture{Title: title}, names), title)
	}
	assert.True(t, mentions(openverse.Picture{Title: "Stairs", Tags: []string{"kobe", "hyogomuseum"}}, names))
	assert.False(t, mentions(openverse.Picture{Title: "Stairs", Tags: []string{"hyogo", "museum"}}, names))
}
