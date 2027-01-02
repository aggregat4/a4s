package web

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/config"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/draft"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/research"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/submit"
)

// describing adds a model to a worker, which answers with answer, or
// refuses when it is empty. It returns the images the model was sent.
func describing(t *testing.T, p *testPortal, worker *submit.Worker, readsImages bool, monthly string, answer *string) *[]string {
	t.Helper()
	var images []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []struct {
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&request))
		var parts []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			ImageURL struct {
				URL string `json:"url"`
			} `json:"image_url"`
		}
		assert.NoError(t, json.Unmarshal(request.Messages[1].Content, &parts))
		assert.Contains(t, parts[0].Text, "Entry: Church of the Light")
		images = append(images, parts[1].ImageURL.URL)
		if *answer == "" {
			http.Error(w, "no images here", http.StatusBadRequest)
			return
		}
		content, _ := json.Marshal(map[string]string{"description": *answer})
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": string(content)}}},
			"usage":   map[string]any{"prompt_tokens": 700, "completion_tokens": 40},
		})
	}))
	t.Cleanup(server.Close)
	reads, _ := json.Marshal(readsImages)
	portal, err := config.Parse([]byte(`{"title": "Tadao Ando", "scope": "Tadao Ando", "budget": {"monthly": ` + monthly + `},
		"model": {"base_url": "` + server.URL + `", "name": "seeing", "reads_images": ` + string(reads) + `, "input_price": 0.5, "output_price": 2}}`))
	require.NoError(t, err)
	drafter, err := draft.New(portal, "key", p.store)
	require.NoError(t, err)
	worker.Researcher = research.New(p.store, worker.Fetcher, drafter, portal.Scope)
	return &images
}

func describeAll(t *testing.T, worker *submit.Worker) {
	t.Helper()
	for range 10 {
		worked, err := worker.DescribeImageNext(context.Background())
		require.NoError(t, err)
		if !worked {
			return
		}
	}
	t.Fatal("the worker never runs out of images")
}

func TestImagesWaitingForReviewAreDescribed(t *testing.T) {
	site, commonsAPI := imageSite(t)
	p, worker := importing(t, commonsAPI)
	id := p.createEntry("Church of the Light", 1989)
	answer := "Daylight  falls through a cross cut\ninto a concrete wall"
	sent := describing(t, p, worker, true, "1", &answer)
	look := func(address string) {
		t.Helper()
		require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+itoa(id)+"/image-imports", url.Values{"url": {address}}).status)
		importOnce(t, worker)
	}
	look(site + "/img/hero.png")
	describeAll(t, worker)
	describeAll(t, worker) // each is described once

	require.Len(t, *sent, 1)
	proposed, err := p.store.ProposedImages(context.Background())
	require.NoError(t, err)
	small, err := p.store.ImageFile(context.Background(), proposed[0].ID, store.SizeSmall)
	require.NoError(t, err)
	assert.Equal(t, "data:"+small.MediaType+";base64,"+base64.StdEncoding.EncodeToString(small.Data), (*sent)[0])
	page := p.get("/curate/images").body
	assert.Contains(t, page, ">Daylight falls through a cross cut into a concrete wall</textarea>")
	assert.Contains(t, page, "Description drafted by seeing (description-v1).")
	spent, err := p.store.MonthSpent(context.Background(), store.CurationPurposes...)
	require.NoError(t, err)
	assert.EqualValues(t, 700*0.5+40*2, spent)

	// A refusal is shown, and the image can be approved without a
	// description: the public gets the entry's title.
	answer = ""
	look(site + "/img/inside.png")
	describeAll(t, worker)
	require.Len(t, *sent, 2)
	assert.Contains(t, p.get("/curate/images").body, "No description could be drafted: the model API answered 400")
	proposed, err = p.store.ProposedImages(context.Background())
	require.NoError(t, err)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/images/"+itoa(proposed[1].ID)+"/approve", url.Values{
		"entry": {itoa(id)}, "alt": {""}, "licence": {"permission"}, "published": {"on"},
	}).status)
	for _, path := range []string{"/works/" + itoa(id), "/recent"} {
		assert.Contains(t, p.follow(path).body, `alt="Church of the Light"`, path)
	}
	assert.Contains(t, p.get("/feed.xml").body, `alt=&#34;Church of the Light&#34;`)
	assert.Contains(t, p.get("/curate/entries/"+itoa(id)).body, "No description</h3>")
}

func TestImagesAreNotDescribedWithoutAModelThatReadsThemOrBudget(t *testing.T) {
	for _, test := range []struct {
		reads   bool
		monthly string
		shown   string
	}{{false, "1", ""}, {true, "0.001", "Describing it would go over this month&#39;s budget for curation."}} {
		site, commonsAPI := imageSite(t)
		p, worker := importing(t, commonsAPI)
		id := p.createEntry("Church of the Light", 1989)
		answer := "x"
		sent := describing(t, p, worker, test.reads, test.monthly, &answer)
		require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+itoa(id)+"/image-imports", url.Values{"url": {site + "/img/hero.png"}}).status)
		importOnce(t, worker)
		describeAll(t, worker)
		assert.Empty(t, *sent)
		page := p.get("/curate/images").body
		if test.shown != "" {
			assert.Contains(t, page, test.shown)
		} else {
			assert.NotContains(t, page, "could be drafted")
			assert.NotContains(t, page, "being drafted")
		}
	}
}
