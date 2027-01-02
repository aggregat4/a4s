# Mini Portals

A small, hand-curated index of links on one topic. Each portal runs as its
own instance with its own database, curators and theme. The first portal
covers the work of Tadao Ando. See [`spec.md`](spec.md) for what the app is
meant to become; phases 1 (the manual curation loop), 2 (submitting a URL),
3 (seeding the catalog), 4 (monitoring and finding sources), 5 (images)
and 6 (corpus health and redrafting) are built.

## Running it

```bash
task mini-portals:run
```

serves the Ando portal in dev mode on <http://localhost:8090>, with its
database in `data/dev.db`. In dev mode you are a curator: the curator UI is
at <http://localhost:8090/curate>.

A portal is described by a JSON file, which may have `//` comments and
trailing commas: its title, what it is about, its theme, and the model and
monthly budget that draft its proposals
([`internal/config`](internal/config/config.go) lists every setting). The
Ando portal's is [`deploy/config/mini-portals-ando/portal.json`](../../deploy/config/mini-portals-ando/portal.json).
Deployment settings, including signing in through the A4S OpenID Provider
and the model's API key, come from the environment and are listed at the
top of [`cmd/server/main.go`](cmd/server/main.go).

## Sources

What the portal knows comes from these sources. Each proposes, and a curator
decides. The curator's Sources page shows how the latest run of each went and
how many of its proposals were kept.

| Purpose | Source | Turned on by | Key | Cost and limits | Terms |
| --- | --- | --- | --- | --- | --- |
| [Entries](#finding-entries) | Wikidata | `seed.wikidata` | none | free; a query may take a minute | data in the public domain ([CC0](https://www.wikidata.org/wiki/Wikidata:Licensing)) |
| [Entries](#finding-entries) | Wikimedia Commons | `seed.commons` | none | free; asked [one request at a time](https://www.mediawiki.org/wiki/API:Etiquette) | facts only; pictures as below |
| [Locations](#filling-in-locations) | Wikidata | `seed.wikidata` | none | as above | as above |
| [Locations](#filling-in-locations) | Nominatim | `map.places` | none | free; one request a second, none automatic | [usage policy](https://operations.osmfoundation.org/policies/nominatim/); credit OpenStreetMap |
| [Links](#finding-links) | Brave Search | `search`, with `monitoring` or `finding` | `MINIPORTALS_SEARCH_API_KEY` | `price_per_query`, within `budget.monitoring` | [terms](https://api-dashboard.search.brave.com/terms-of-service); only the addresses are used |
| [Links](#finding-links) | Feeds | `monitoring.feeds` | none | free; drafting what they give is paid | each site's own |
| [Pictures](#finding-pictures) | Openverse | `images.openverse` | `MINIPORTALS_OPENVERSE_CLIENT_ID` and `_SECRET` | free; 100 searches a minute, 10,000 a day | [terms](https://docs.openverse.org/terms_of_service.html): a note in the footer |
| [Pictures](#finding-pictures) | Wikimedia Commons | always on | none | free; `images.per_source` from one category | each picture's licence, which [asks for credit](https://commons.wikimedia.org/wiki/Commons:Reusing_content_outside_Wikimedia) |
| [Pictures](#finding-pictures) | Pages and files | always on | none | free; `images.per_source` from one address | unknown, so pictures stay private until a curator decides |

The services are asked one request at a time. One that asks for a pause, or
says that a limit is reached, is left alone until it is over
([`internal/webapi`](internal/webapi/webapi.go)). Sites are read by the rules
in [Submitting a page](#submitting-a-page).

A new source needs a client, a name for its proposals in
[`internal/store/sources.go`](internal/store/sources.go), a card in
[`internal/web/sources.go`](internal/web/sources.go) and a row above.

### Finding entries

The catalog starts from Wikidata. The portal's file names a property and
an item, and every item that names it there is one of the portal's works:
for Ando, architect (`P84`) Tadao Ando (`Q208220`). "Propose works from
Wikidata" on the curator's New entries page asks for them in the
background. Each work not yet in the catalog, and not rejected before,
becomes a proposal with its names in the portal's languages, its type, its
year, its location and its Wikipedia article as the first link. The curator corrects and
approves it, or rejects it. Wikidata's years can be the founding of an
institution rather than the building's opening, so check them.

Seeding can run again at any time, to find works added to Wikidata since or
missed before. Nothing reviewed comes back: a run proposes only items that
are neither an entry nor were proposed before, and says how many works it
found, how many of them were new and how many known already.

Wikimedia Commons can add to these. `seed.commons` names a category there that
has a subcategory for each work:

```json
"seed": { "wikidata": { … }, "commons": { "category": "Buildings by Andō Tadao" } }
```

"Propose works from Commons", on the same page, proposes each work that is
neither an entry nor was proposed before, by its Wikidata item, its category or
a name. Wikidata gives the details of those linked to it; the others have their
category's name and location, and need a closer look. For an entry without an
image that has a category there, the run also looks for pictures in it, once.

Works that neither has come in through drafting: a submitted page that
is on topic but fits no entry becomes a proposal for a new entry. When the
new work shares a name with an entry, the page is proposed as a link for
that entry instead; when it shares one with a new entry waiting for review,
the page waits as a link for it, which links to the new entry's proposal,
and approving the new entry gives the link its entry. A proposed entry that shares a name with an entry says so on the
New entries page.

### Filling in locations

"Look up locations in Wikidata" on the curator's Locations page fills gaps: it
asks for the locations of the entries that came from Wikidata and have none.
What it finds waits there for review, and is not suggested again once
reviewed. Each point links to OpenStreetMap and, for a portal with a `map`, is
shown on a map above the list. Check the points: a
source may have used another reference system, which puts works in Japan
(Tokyo Datum) or China (GCJ-02) a few hundred metres off. A point that is off can be moved on the map before
it is added. Proposed entries get
their missing location on their form. The page also lists the entries without
a location.

With the address of a [Nominatim](https://nominatim.org/) search in `places`,
the edit page also finds places by name:

```json
"map": { "tiles": "…", "places": "https://nominatim.openstreetmap.org/search" }
```

Only name OpenStreetMap's own server, as above, after reading its
[usage policy](https://operations.osmfoundation.org/policies/nominatim/). It
runs on donated machines: at most one request a second from the whole portal,
no bulk or automatic lookups, no search while typing, and repeated questions
must be answered from a cache. The portal keeps to that. It searches only when
a curator asks, one name at a time with 1.5 seconds between two, remembers
answers for a day, drops what is left when the curator leaves the page, and
asks nothing for as long as the server tells it to stay away. Remove `places`
to stop using it.

### Finding links

With search settings in its file, the portal finds pages itself:

- **Monitoring** runs the file's search queries and reads its trusted feeds
  every `every_hours` (24 unless set). A feed with `match` terms gives only
  the items that name one of them, so that a general architecture feed can
  be read. The "Monitoring" page lists what the portal looks at and its
  latest runs, and "Look now" starts a run at once.
- **Find sources**, on an entry's page, searches for the entry's title and
  first other names (`finding.names`, 3 unless set), each with the words
  `finding.context` gives for its language: for Ando, "Tadao Ando" after an
  English name and "安藤忠雄" after a Japanese one, which is searched for in
  Japanese, in Japan.

Found pages are cleaned of tracking parameters and fragments, and those
already linked, waiting or reviewed are left out. The rest, up to `max_new`
a run, are read and drafted like submitted pages, taken in turns from each
search and feed so that one cannot fill the run; the inbox says how each
was found. A found page that drafting judges to be about no work is not
proposed, and searches leave it out from then on. A found page that cannot
be read stays out of the inbox too: the run counts it, and the Monitoring
page lists the latest ones with the reason. When reading it again would not
help, because the site refuses it, robots.txt keeps robots out or the page
has no text, as video pages do, searches leave it out from then on; a page
that timed out or met a server error is read again when a search finds it
again. A found page that waits in the inbox for another reason, such as the
budget, and that a curator dismisses is left out as well. A curator may
still submit any of them.

Searches and the drafting of found pages are paid within
`budget.monitoring`, half the monthly budget unless set, so that monitoring
cannot spend what submitted pages need. A search over that limit is not
made, and the run says it paused. Search results are used only for their
addresses; the portal reads each page itself. Results from the sites in
`search.skip_sites`, such as video sites whose pages have no text to read,
are left out before they are read; a site there covers its subdomains, and
the Monitoring page names them.

The portal searches with the [Brave Search API](https://brave.com/search/api/).
Set `MINIPORTALS_SEARCH_API_KEY` to a key from
<https://api-dashboard.search.brave.com>, check `price_per_query` against
Brave's current prices, and set a monthly limit on the key there as well.
The Ando portal's `portal.json` has search, monitoring and finding
settings.

### Finding pictures

An entry's curator page looks for images at an address:
a web page, an image file, or a file or category on Wikimedia Commons. Looking happens
in the background and follows robots.txt; what is found waits on the
Images page for review. Approving a link, or a new entry with a first link,
can look for that page's images too, and a work from Wikidata offers its
picture on Commons. Pictures on Commons, also those a Wikipedia page shows,
come with their author and licence from Commons' API.
From a category, up to `images.per_source` (6) of its first 50 files are
proposed, each photographer's first before anyone's second.

With `images.openverse` in the portal's file, curators can also search
[Openverse](https://openverse.org) for openly licensed pictures on Flickr,
Wikimedia Commons and other sites: for one entry on its page, or for every
entry without an image on the Images page. Up to three of an entry's names
are searched for, and only pictures whose title or tags have one of its names
are proposed: at most four at a time, two by one photographer. Pictures that
name the portal's `subject` come first. CC BY, CC BY-SA, CC0 and Public
Domain Mark are taken unless `licences` says otherwise. Openverse does not
vouch for licences, so look at a picture's page before publishing it.

Openverse needs a free registration, with the address confirmed by the link
it sends ([how to register](https://api.openverse.org/v1/#tag/auth)). Set
`MINIPORTALS_OPENVERSE_CLIENT_ID` and `MINIPORTALS_OPENVERSE_CLIENT_SECRET`
to what it gives. Its [terms](https://docs.openverse.org/terms_of_service.html)
ask for a note that the site uses it, which the public pages then have in
their footer.

## Locations and maps

An entry has any number of locations, each with an optional label; most have
one. Coordinates are WGS 84 latitude and longitude in decimal degrees, as
OpenStreetMap and Wikidata have them. Seeding reads them from Wikidata, where
coordinates less than 250 metres apart count as one place noted twice, and
curators edit them on the entry's page.

With a `map` in the portal's file, `/map` shows all located entries and each
entry's page its own locations:

```json
"map": { "tiles": "https://vector.openstreetmap.org/shortbread_v1/{z}/{x}/{y}.mvt" }
```

The address is of vector tiles in the
[Shortbread schema](https://shortbread-tiles.org/schema/1.0/). Readers'
browsers ask that server for them directly, once a map comes near the screen;
the request names the portal's origin, as OpenStreetMap's
[usage policy](https://operations.osmfoundation.org/policies/vector/) asks.
The curator's Locations page and an entry's edit page, where points are added
and moved on a map, use OpenStreetMap's
[standard map](https://operations.osmfoundation.org/policies/tiles/) instead,
which names far more buildings, in the local language; `curator_tiles` in `map`
names another server of image tiles up to zoom 19.

Without a `map`, entries list their locations with links to OpenStreetMap.

Only two kinds of pages run a script: those with a map, and the curator pages
on which an entry is chosen, where it makes the list searchable. Without
scripts, the former list coordinates and the latter show a plain list. The
scripts are built from [`client`](client), the maps with OpenLayers, and
embedded in release binaries; other builds read them from
`MINIPORTALS_CLIENT_DIR`, as `task mini-portals:run` does.
A one-line patch in [`patches`](../../patches) keeps OpenLayers within the
pages' Trusted Types.

## Looking entries up

With a `lookup`, the pages where curators review entries link to a web search
for the entry's title and the portal's subject:

```json
"lookup": { "name": "Google", "url": "https://www.google.com/search?q={searchTerms}" }
```

`url` is an [OpenSearch URL template](https://github.com/dewitt/opensearch), so
any search engine that has one will do; its optional parameters are left empty.
The subject is the portal's title, unless `subject` names a better one to search
for. The portal sends nothing to the search engine itself.

## Submitting a page

A curator submits an address in the inbox, or with the bookmarklet shown
there. The portal reads the page in the background: it follows the site's
robots.txt, waits between requests to one site, and keeps a snapshot of the
text it read. Without a model, the page becomes a proposal with its title.
With one, the model picks the matching entry and drafts an annotation and a
supporting excerpt; the inbox shows its confidence and reasons, and the
model, prompt version and snapshot are kept with the proposal.

A curator approves a proposed link for the entry it belongs to. When no
entry fits, the card also takes a new entry's title, type and year: the
entry is added and the link published on it in one step.

Every model call is paid out of the monthly budget. A call first reserves
the most it can cost (its request plus its longest answer); afterwards the
reservation becomes what the API reports. A call that would go over the
budget is not made, and its submission waits for a retry. A call cut short
by a restart counts at what it reserved. The inbox shows what this month
has cost.

The Ando portal's [`portal.json`](../../deploy/config/mini-portals-ando/portal.json)
drafts with DeepSeek V4.1 Flash on Mistral's EU endpoint and searches with
Brave; [`portal-dev.json`](../../deploy/config/mini-portals-ando/portal-dev.json)
is the same portal without them, for running it without keys. Check the
model name and prices against Mistral's current price list, and set
`MINIPORTALS_MODEL_API_KEY` to a key from <https://console.mistral.ai>.
Set a spending limit on the key there as well: the portal's budget relies on
the prices in its file.

## Images

An entry's curator page takes uploads, and pictures the portal
[finds](#finding-pictures) wait on the Images page for review.

An image can have a description for those who cannot see it, who get the
entry's title otherwise. With a model that takes images (`"reads_images": true`
in its settings), the description of each image that waits for review is
drafted from its 640-pixel copy, for the curator to check. That costs a
fraction of a cent, and counts towards the budget for curation. Images a
curator uploads are not described.

Every image has a credit and a licence status: open, used with permission,
unknown or restricted. Only published images are shown to the public, with
their credit; one is published when the curator ticks Published, which
starts ticked for open and permitted images. Images are scaled to at most
2000 pixels, with a 640-pixel copy for galleries and a thumbnail for the
index whose shorter side is 160 pixels, and encoded afresh, which drops what
else a file carries, such as where a photo was taken. The index shows each
entry with the thumbnail of its first published image; a theme sets its
size, shape and the blank shown for entries without one
(`--portal-thumb-size`, `--portal-thumb-ratio`,
`--portal-thumb-placeholder`). Every size lives in the database, so the
database's backup holds them. The portal's file can change the limits under
`images` ([`internal/config`](internal/config/config.go)).

## Health

The curator's Health page counts the catalog's entries, links and
published images and what waits for review, and lists the entries without
a link, for "Find sources" to fill.

An entry is verified once a curator confirms it on its page. Entries from
seeding and drafting start unverified, and the Health page lists them
oldest first, so that checking the catalog is a queue; one a curator adds
by hand is verified as it is added. Editing an entry keeps it verified.
Only curators see verification.

An entry that turns out wrong, such as a work by someone else, is
discarded from its page, with a reason. It is hidden from the public site
and its news with its links and images, and kept: seeding skips its
Wikidata item, and drafting still sees it, so that a page about it is not
proposed for it or as a new entry. The Health page lists discarded entries,
and restoring one puts it back as it was.

Published links are checked in the background, one site request at a
time, every 30 days (`links.every_days`), at most 20 at a time
(`links.per_run`). A link that fails, answering 404 or 500 or not at all,
is checked again a day later; failing twice in a row makes it dead. A dead
link sends readers to its copy on the Wayback Machine when there is one,
says that the page is gone, and is listed on the Health page for the
curator to correct or remove. A site that answers 401, 403 or 429 to
robots, and a page robots.txt keeps robots from, is not counted as dead.
Correcting a link's address checks it afresh. Checking costs nothing.
Work a curator asks for, such as research or a redraft, stops a batch of
checks and goes first.

A link whose annotation, or its entry's post, was drafted from its page is
read again when it answers a check, and research and drafting read pages
too. When a page's text differs from the text the annotation or post was
drafted from, the Health page and the entry's page flag it. The curator
redrafts what changed or records that it still holds. A page read again
whose text, title and address did not change is not kept again, by link
checks, research or drafting.

Entries that share a name, as a title or another name, are listed as
possible duplicates; names are compared without case, punctuation or
full-width forms. Merging one entry into another moves its links and images
there, leaving out those the other has, adds its names, fills in the
type, year, post and Wikidata item the other lacks, and moves its news and
pending work. The merged entry is kept as discarded, so nothing proposes it
again, and its address redirects. "Not the same" keeps a pair apart for
good.

## Researching an entry

With a model, an entry's page has a Research section. Research reads the
entry's links again, at most eight, falling back on the page a link was
drafted from when it cannot be read now, and has the model write a précis:
what the pages agree on and how they tie the work to the portal's topic,
where they disagree with the entry, and what it lacks, each claim citing
the page it comes from. A précis says when no page connects the work to
the topic, since the entry may then be wrong. With finding sources set up,
research also searches for more pages, as "Find sources" does.

From the précis the curator confirms the entry, applies the corrections to
its title, year or type the pages support, each shown against what the
entry has, or discards it. Nothing changes until a correction is applied.
Every précis is kept with the pages it was read from, which say when they
changed since their link was drafted; earlier ones are listed under the
latest.

Several unverified entries are researched at once from the Health page:
choosing them shows what their research can cost at most, and what
curation has spent this month, before it starts. The list says which
entries were researched, and when.

## Drafting posts

With a model, the model drafts an entry's Markdown post, or extends the
one it has, from the latest précis and the pages it was read from (or,
without a précis, the entry's links read again), optionally following an
instruction such as "shorter". Claims link to the pages they come from;
a link to any other address is dropped. The draft is shown as a word by
word diff against the post, with a preview, and nothing changes until it
is approved. A draft made before the post was edited cannot replace it.
Posts are drafted for several entries at once from the Entries page,
after seeing what that can cost. The page shows how each draft stands until
it is reviewed: waiting, being drafted, ready to review, or failed and why.

## Redrafting annotations

With a model, each link on an entry's page can have its annotation
redrafted: the link's page is read again (or, when it cannot be, taken as
last read) and the model rewrites the annotation for the page as it reads
now, keeping the wording the page still supports. The redraft is shown as
a diff against the annotation and changes nothing until it is approved; a
redraft made before the annotation was edited cannot replace it. The
Entries page redrafts the annotations of all links of the chosen entries,
and the Health page those of the changed links of the chosen entries, each
after seeing what that can cost. The Health page lists the entries with
post drafts or redrafts waiting for review.

Research, drafting posts and redrafting annotations are paid for within
`budget.curation`, half the monthly budget unless set; their sections show
the most each can cost and what curation has spent this month. For
research and posts, the model's `research_chars` (40,000) bound the page
text sent, and `research_output_tokens` (2,500) the answer; a redraft sends
at most `max_source_chars` of its page and is answered within
`max_output_tokens`, as drafting is.

## Pages

- `/`: the entries, grouped by year
- `/works/{id}/{slug}`: an entry with its post, links and published
  images; an address with an outdated slug redirects to the current one
- `/media/{id}` and `/media/{id}/small`: a published image, cached for a
  year
- `/map`: the entries with a location on a map, for a portal with a `map`
- `/recent` and `/feed.xml`: the latest changes, as a page and an Atom feed
- `/curate`: the inbox: submitting pages, reviewing proposals, and from
  there the entries

## Themes

The public pages share one set of HTML. A portal styles them with a
`theme.css` in the folder named by its file's `theme`, served at
`/theme/`. The theme loads after the base stylesheet
([`internal/web/static/public.css`](internal/web/static/public.css)): it sets
the `--portal-*` custom properties, `--portal-map-*` for the maps' colours
among them, and may add rules of its own. Without a
theme folder, a plain theme built into the binary is used.
[`deploy/config/mini-portals-ando/theme`](../../deploy/config/mini-portals-ando/theme) is the Ando portal's theme.
