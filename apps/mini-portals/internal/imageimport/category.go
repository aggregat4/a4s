package imageimport

import (
	"context"
	"errors"
	"sort"
	"strings"
)

// importCategory proposes pictures from a category on Wikimedia Commons,
// taken from each photographer in turn. Of a large category, only the first
// files are looked at.
func (im *Importer) importCategory(ctx context.Context, entryID int64, name string, budget int64, result *Result) error {
	files, err := im.commonsInfo(ctx, map[string]string{
		"generator": "categorymembers", "gcmtitle": "Category:" + name, "gcmtype": "file", "gcmlimit": "50",
	})
	if err != nil {
		return err
	}
	var pictures []commonsInfo
	for _, file := range files {
		// Drawings and recordings are not what an entry is shown with.
		if strings.HasPrefix(file.mediaType, "image/") && !strings.HasPrefix(file.mediaType, "image/svg") {
			pictures = append(pictures, file)
		}
	}
	if len(pictures) == 0 {
		return errors.New("the category has no pictures of its own")
	}
	for _, picture := range inTurns(pictures) {
		switch {
		case result.Proposed >= im.settings.PerSource:
			result.Skipped = append(result.Skipped, skipTooMany)
			continue
		case budget <= 0:
			result.Skipped = append(result.Skipped, skipBudget)
			continue
		}
		if err := im.importCommonsFile(ctx, entryID, picture, &budget, result); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			result.failed(skipFailed, err)
		}
	}
	return nil
}

// inTurns orders pictures by name, the first of each photographer before the
// second of any.
func inTurns(pictures []commonsInfo) []commonsInfo {
	sort.Slice(pictures, func(i, j int) bool { return pictures[i].page < pictures[j].page })
	turn := make(map[string]int, len(pictures))
	seen := map[string]int{}
	for _, p := range pictures {
		turn[p.page] = seen[p.input.Credit]
		seen[p.input.Credit]++
	}
	sort.SliceStable(pictures, func(i, j int) bool { return turn[pictures[i].page] < turn[pictures[j].page] })
	return pictures
}
