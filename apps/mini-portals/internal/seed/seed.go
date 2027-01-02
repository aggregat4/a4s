// Package seed proposes a portal's catalog from Wikidata: every item that
// names the portal's subject in one property, such as the works whose
// architect (P84) is Tadao Ando (Q208220).
package seed

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/config"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/webapi"
)

// Seeder reads a portal's works from Wikidata.
type Seeder struct {
	settings config.Wikidata
	api      *webapi.Client
}

// New returns a Seeder for a portal's Wikidata settings.
func New(settings config.Wikidata, userAgent string) *Seeder {
	return &Seeder{settings: settings, api: webapi.New(webapi.Options{
		Service: "Wikidata", UserAgent: userAgent, Timeout: 90 * time.Second, Interval: time.Second,
		Detail: func(body []byte) string { return fmt.Sprintf("%.300s", strings.TrimSpace(string(body))) },
	})}
}

var (
	propertyPattern = regexp.MustCompile(`^P[1-9][0-9]*$`)
	itemPattern     = regexp.MustCompile(`^Q[1-9][0-9]*$`)
	languagePattern = regexp.MustCompile(`^[a-z]{2,3}(-[a-z]+)?$`)
)

// Query is the SPARQL query for the settings' works: per item, its labels
// and aliases in the portal's languages, its type, its dates, its
// coordinates, and its Wikipedia articles.
func Query(settings config.Wikidata) (string, error) {
	if !propertyPattern.MatchString(settings.Property) || !itemPattern.MatchString(settings.Item) {
		return "", fmt.Errorf("seed: %q and %q are not a Wikidata property and item", settings.Property, settings.Item)
	}
	return detailsQuery(settings.Languages, `?item wdt:`+settings.Property+` wd:`+settings.Item+` .`)
}

// detailsQuery asks for the details of each ?item that selection finds.
func detailsQuery(codes []string, selection string) (string, error) {
	var languages []string
	for _, language := range codes {
		if !languagePattern.MatchString(language) {
			return "", fmt.Errorf("seed: %q is not a language code", language)
		}
		languages = append(languages, strconv.Quote(language))
	}
	in := strings.Join(languages, ", ")
	return `SELECT ?item ?topic ?label ?labelLang ?alias ?type ?opening ?inception ?start ?article ?articleLang ?image ?coordinates WHERE {
  ` + selection + `
  { ?item rdfs:label ?label BIND(LANG(?label) AS ?labelLang) FILTER(?labelLang IN (` + in + `)) }
  UNION { ?item skos:altLabel ?alias FILTER(LANG(?alias) IN (` + in + `)) }
  UNION { ?item wdt:P31 ?class . ?class rdfs:label ?type FILTER(LANG(?type) = ` + languages[0] + `) }
  UNION { ?item wdt:P1619 ?opening }
  UNION { ?item wdt:P571 ?inception }
  UNION { ?item wdt:P580 ?start }
  UNION { ?item wdt:P18 ?image }
  UNION { ?item wdt:P625 ?coordinates }
  UNION { ?article schema:about ?item ; schema:inLanguage ?articleLang ; schema:isPartOf ?wiki .
          ?wiki wikibase:wikiGroup "wikipedia" FILTER(?articleLang IN (` + in + `)) }
}`, nil
}

// Proposals reads the works from Wikidata as seeded entry proposals, by
// year.
func (s *Seeder) Proposals(ctx context.Context) ([]store.EntryProposalInput, error) {
	query, err := Query(s.settings)
	if err != nil {
		return nil, err
	}
	answer, err := s.ask(ctx, query)
	if err != nil {
		return nil, err
	}
	return s.collect(answer), nil
}

// Describe reads the details of items, by item. An item for a category, as
// Wikimedia's sites have them, is taken for the work the category is about.
// Items without a name in the portal's languages are left out.
func (s *Seeder) Describe(ctx context.Context, items []string) (map[string]store.EntryProposalInput, error) {
	described, topics, err := s.details(ctx, items)
	if err != nil || len(topics) == 0 {
		return described, err
	}
	var works []string
	for _, topic := range topics {
		works = append(works, topic)
	}
	sort.Strings(works)
	byWork, _, err := s.details(ctx, works)
	if err != nil {
		return nil, err
	}
	for item, topic := range topics {
		delete(described, item)
		if p, ok := byWork[topic]; ok {
			described[item] = p
		}
	}
	return described, nil
}

// details reads the details of items, and the work that each item for a
// category is about. The hint has Wikidata start from the items, as written:
// left to choose, it starts from Wikipedia's articles and may give up. See
// https://www.wikidata.org/wiki/Wikidata:SPARQL_query_service/query_optimization.
func (s *Seeder) details(ctx context.Context, items []string) (described map[string]store.EntryProposalInput, topics map[string]string, err error) {
	if len(items) == 0 {
		return nil, nil, nil
	}
	values, err := itemValues(items)
	if err != nil {
		return nil, nil, err
	}
	query, err := detailsQuery(s.settings.Languages, `hint:Query hint:optimizer "None" .
  VALUES ?item {`+values+` }
  { ?item wdt:P301 ?topic }
  UNION`)
	if err != nil {
		return nil, nil, err
	}
	answer, err := s.ask(ctx, query)
	if err != nil {
		return nil, nil, err
	}
	described, topics = map[string]store.EntryProposalInput{}, map[string]string{}
	for _, p := range s.collect(answer) {
		described[p.Wikidata] = p
	}
	for _, row := range answer.Results.Bindings {
		if topic := strings.TrimPrefix(row["topic"].Value, entityPrefix); itemPattern.MatchString(topic) {
			topics[strings.TrimPrefix(row["item"].Value, entityPrefix)] = topic
		}
	}
	return described, topics, nil
}

// ask sends Wikidata a SPARQL query.
func (s *Seeder) ask(ctx context.Context, query string) (results, error) {
	var answer results
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.settings.Endpoint,
		strings.NewReader(url.Values{"query": {query}}.Encode()))
	if err != nil {
		return answer, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/sparql-results+json")
	body, err := s.api.Do(req, 32<<20)
	if err != nil {
		return answer, err
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return answer, fmt.Errorf("Wikidata's answer is not the JSON asked for: %w", err)
	}
	return answer, nil
}

// entityPrefix starts the address of an item in an answer.
const entityPrefix = "http://www.wikidata.org/entity/"

type results struct {
	Results struct {
		Bindings []map[string]struct {
			Value string `json:"value"`
		} `json:"bindings"`
	} `json:"results"`
}

// work gathers what the query says about one item.
type work struct {
	labels    map[string]string
	aliases   []string
	types     []string
	opening   int
	inception int
	start     int
	articles  map[string]string
	images    []string
	points    []string
}

func (s *Seeder) collect(answer results) []store.EntryProposalInput {
	works := map[string]*work{}
	var order []string
	for _, row := range answer.Results.Bindings {
		qid := strings.TrimPrefix(row["item"].Value, entityPrefix)
		if !itemPattern.MatchString(qid) {
			continue
		}
		w, ok := works[qid]
		if !ok {
			w = &work{labels: map[string]string{}, articles: map[string]string{}}
			works[qid] = w
			order = append(order, qid)
		}
		if v := row["label"].Value; v != "" {
			w.labels[row["labelLang"].Value] = v
		}
		if v := row["alias"].Value; v != "" {
			w.aliases = append(w.aliases, v)
		}
		if v := row["type"].Value; v != "" {
			w.types = append(w.types, v)
		}
		w.opening = earliest(w.opening, row["opening"].Value)
		w.inception = earliest(w.inception, row["inception"].Value)
		w.start = earliest(w.start, row["start"].Value)
		if v := row["image"].Value; v != "" {
			w.images = append(w.images, v)
		}
		if v := row["coordinates"].Value; v != "" {
			w.points = append(w.points, v)
		}
		if v := row["article"].Value; v != "" {
			w.articles[row["articleLang"].Value] = v
		}
	}

	var proposals []store.EntryProposalInput
	for _, qid := range order {
		w := works[qid]
		p := store.EntryProposalInput{
			Wikidata:  qid,
			SourceURL: "https://www.wikidata.org/wiki/" + qid,
			MadeBy:    "seed",
		}
		// The title is the label in the first language that has one; the
		// other labels and the aliases become aliases.
		for _, language := range s.settings.Languages {
			label := w.labels[language]
			if label == "" {
				continue
			}
			if p.Title == "" {
				p.Title = label
			} else {
				p.Aliases = append(p.Aliases, label)
			}
		}
		if p.Title == "" {
			// Wikidata knows the item by no name in the portal's languages.
			continue
		}
		p.Aliases = unique(append(p.Aliases, w.aliases...), p.Title)
		sort.Strings(w.types)
		if len(w.types) > 0 {
			p.Type = w.types[0]
		}
		// The opening date is the building's; an inception date may be the
		// institution's, which can be far older.
		for _, year := range []int{w.opening, w.inception, w.start} {
			if year != 0 {
				p.Year = year
				break
			}
		}
		for _, language := range s.settings.Languages {
			if article := w.articles[language]; article != "" {
				p.URL = article
				p.LinkTitle = p.Title + " – Wikipedia"
				break
			}
		}
		p.Locations = locations(w.points)
		// The picture is offered when the entry is approved. Of several,
		// the first by name is taken, so that runs agree.
		sort.Strings(w.images)
		for _, image := range w.images {
			if page := commonsPage(image); page != "" {
				p.ImageURL = page
				break
			}
		}
		proposals = append(proposals, p)
	}
	sort.SliceStable(proposals, func(i, j int) bool {
		a, b := proposals[i].Year, proposals[j].Year
		if (a == 0) != (b == 0) {
			return b == 0
		}
		return a < b
	})
	return proposals
}

// earliest keeps the earlier of a year and the year of an xsd:dateTime.
func earliest(year int, dateTime string) int {
	if dateTime == "" {
		return year
	}
	t, err := time.Parse(time.RFC3339, dateTime)
	if err != nil {
		return year
	}
	if year == 0 || t.Year() < year {
		return t.Year()
	}
	return year
}

func unique(names []string, title string) []string {
	seen := map[string]bool{strings.ToLower(title): true}
	var out []string
	for _, name := range names {
		key := strings.ToLower(strings.TrimSpace(name))
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, strings.TrimSpace(name))
	}
	return out
}

// commonsPage turns the address Wikidata gives for a picture,
// http://commons.wikimedia.org/wiki/Special:FilePath/Name%20of%20file.jpg,
// into the file's page on Wikimedia Commons.
func commonsPage(filePath string) string {
	u, err := url.Parse(filePath)
	if err != nil || u.Host != "commons.wikimedia.org" {
		return ""
	}
	name, ok := strings.CutPrefix(u.Path, "/wiki/Special:FilePath/")
	if !ok || name == "" || strings.Contains(name, "/") {
		return ""
	}
	page := url.URL{Scheme: "https", Host: "commons.wikimedia.org", Path: "/wiki/File:" + strings.ReplaceAll(name, " ", "_")}
	return page.String()
}
