# Changelog

All notable changes to Mini Portals are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

Release notes for a tag are taken from the matching version section, so the
`Unreleased` section is renamed to the release version when a release is cut.

## [Unreleased]

## [v0.12.1] - 2027-01-02

### Changed

- An entry's images are shown right after its post, before the map and the
  links.
- The footer's note on Openverse says that some of the pictures were found
  with it, and that the site is not endorsed or certified by it.

## [v0.12.0] - 2027-01-02

### Added

- Curators can search Openverse for openly licensed pictures: of one entry, on
  its page, or of every entry without an image, under Images. Pictures named
  after the entry wait for review with their photographer and licence.
  `images.openverse` in the configuration turns it on, and it needs a free
  registration with Openverse.
- Works can be proposed from a category on Wikimedia Commons that has a
  subcategory for each, named by `seed.commons` in the configuration. Entries
  without an image get pictures from theirs, to review. A category's address
  also works under "Look for images" on an entry's page.
- A Sources page for curators shows where proposals come from, how each
  source's latest run went, and how many of its proposals were approved or
  rejected.

### Changed

- When Wikidata, Brave or Openverse ask for a pause, the portal leaves them
  alone until it is over, and says until when.
- The Monitoring page is now reached from the Sources page.

## [v0.11.0] - 2027-01-02

### Added

- The entries list shows which posts wait to be drafted, are being drafted,
  are ready to review or could not be drafted, and why.

## [v0.10.0] - 2027-01-02

### Added

- The model drafts the descriptions of images that wait for review, when
  `reads_images` in the configuration says it takes images.
- The entries list shows which entries are verified.

### Changed

- An image's description is optional. Without one, those who cannot see the
  image get the entry's title.

## [v0.9.0] - 2027-01-02

### Added

- Entries under review link to a web search for their title and the portal's
  subject: on their edit page, under New entries and on the Locations page.
  `lookup` in the configuration names the search engine; without it there are
  no such links.

## [v0.8.0] - 2027-01-02

### Changed

- Entries are chosen from a list that can be searched by title, year and other
  names, in the inbox, on the Images page and when merging.

## [v0.7.0] - 2027-01-02

### Added

- A suggested location that is off can be corrected on the Locations page:
  "Move" and then the right spot on the map, before adding it.
- An entry's edit page has a map to add and move its locations on, instead of
  typing coordinates.
- An entry's edit page finds its place in OpenStreetMap by the entry's title
  and other names, or by another name. A portal turns this on by naming a
  Nominatim search in `places` in its file's `map`.

### Changed

- The map on the Locations page is OpenStreetMap's standard one, which names
  buildings, shops and paths, so that suggested locations can be checked on
  it. A portal can name another with `curator_tiles` in its file's `map`. The
  public maps stay as they are.

## [v0.6.0] - 2027-01-02

### Added

- Entries have locations: any number of coordinates, each with an optional
  label. Seeding reads them from Wikidata, and curators edit them.
- The curator's Locations page looks up in Wikidata where the entries without a
  location are, and lists what it finds for review.
- An entry's page has a map of its locations, drawn on OpenStreetMap's vector
  tiles in the colours of the portal's theme. Portals name the tile server in
  their file's `map`; without it, the page lists the locations.
- A Map page shows all entries with a location. Nearby ones are drawn as one
  marker with their number, which zooms in on them when chosen.
- The Locations page shows a suggested location on a map, among its streets
  and buildings, to check it without leaving the list.

## [v0.5.1] - 2026-12-30

### Fixed

- Portals have an icon on the home screen of phones and tablets.

## [v0.5.0] - 2026-12-30

### Added

- Pages have an icon in the browser's tab: a lit doorway under an arch.

### Fixed

- The server refuses to start with the example text of the environment template
  as its `MINIPORTALS_SESSION_KEY`. Anyone who knew it could forge a session.

## [v0.4.0] - 2026-12-25

### Added

- A portal's file may have `//` and `/* */` comments and trailing commas, and
  errors in it name the line.

### Fixed

- An OpenID Provider that cannot be reached at start is reported as an error
  message, instead of a crash.
- A change is on disk before the server confirms it, so a power failure no longer
  undoes the last ones.
- The cookie that belongs to a sign-in in progress is sent over HTTPS only, like
  the session cookie.

## [v0.3.0] - 2026-12-24

### Changed

- You stay signed in while you use the app. The session ends after 30 days
  without use; before, it ended 30 days after signing in.

### Fixed

- Signing in no longer ends on a bare "Unauthorized" page when it takes longer
  than 5 minutes: there is an hour, and a failed attempt offers to try again.
  Several tabs can sign in at the same time and each return to their page.
- Sending a form after the session ended leads back to the app after signing in,
  not to an error page. The form has to be sent again.
- An upgrade that fails while it changes the database leaves the database as it
  was, so it can be tried again. Before, a half-finished step made every later
  start fail.

### Security

- The portal refuses to read pages from more kinds of internal address, such as
  those of VPNs, and from services that only the server itself can reach on its
  public address.
- After signing in, users always stay on this site. Before, a link to it with
  two slashes in front of another site's name led there after the sign-in.

## [v0.2.0] - 2026-12-20

### Added

- A proposed link that no entry fits can be approved for a new entry,
  written on its card in the inbox.
- `search.skip_sites` in the portal's file leaves out search results from
  sites such as video sites, whose pages have no text to read.

### Changed

- A page that monitoring or "Find sources" found and that cannot be read no
  longer waits in the inbox. Its run counts it and the Monitoring page lists
  it; when reading it again would not help, such as a page the site refuses
  or one without text, it is not looked at again.
- A link waiting for a new entry links to that entry's proposal under New
  entries.

## [v0.1.0] - 2026-12-20

### Added

- A public index of entries grouped by year, entry pages with a Markdown post
  and curated links, a page of recent changes and an Atom feed of them.
- A curator UI behind the A4S OpenID Provider: an inbox where proposed links
  are edited and approved or rejected, and pages to add and edit entries and
  their links.
- Portal themes: the public pages share one set of HTML, and a portal styles
  them with its own `theme.css`. A theme for the Tadao Ando portal.
- `/healthz` and `/version` endpoints, a strict Content Security Policy and
  revalidated, ETag-cached stylesheets.
- Submitting a page: a curator submits an address in the inbox or with a
  bookmarklet, and the portal reads it in the background, following
  robots.txt, and proposes it. A portal with a model has it drafted: the
  matching entry, an annotation and an excerpt, with the model's confidence
  and reasons and the page as it was read kept alongside.
- A monthly budget for model calls: each call reserves its highest cost
  first, a call over the budget is not made, and the inbox shows what the
  month has cost.
- A portal's file, named by `MINIPORTALS_CONFIG`, sets its title, scope,
  theme, model and budget. Without a user agent of its own, the portal
  names itself with its address and the project's, as Wikimedia asks of
  tools.
- Seeding the catalog from Wikidata: the portal's file names the works to
  take (for Ando, every item whose architect is Tadao Ando), and a curator
  starts a run on the new "New entries" page. Each work not yet known is
  proposed with its English and Japanese names, type, year and Wikipedia
  article; approved and rejected works are not proposed again. Run again,
  it finds works added to Wikidata since, and says how many works it found,
  how many were new and how many known already.
- Entries have other names, in any language. They are shown on the public
  entry page and help drafting match sources.
- A drafted page that is on topic but fits no entry is proposed as a new
  entry, with the page as its first link.
- Images: a curator uploads them on an entry's page, or has the portal look
  for them at an address (a page, an image, or a file on Wikimedia Commons)
  and reviews what it found on the new "Images" page. Approving a link or a
  new entry can look for its page's images, and a work from Wikidata offers
  its picture on Commons. Every image has a description, a credit and a
  licence status; those from Commons bring their author and licence. An
  image whose licence is unknown or restricted stays private until a
  curator publishes it.
- Entry pages show their published images in a gallery, with each image's
  credit and licence, and new images appear in `/recent` and the feed.
- The index shows each entry with a thumbnail of its first published image.
  Entries without one keep a blank space, so that the titles line up, and an
  index without any images looks as before.
- Images are kept in the database in three sizes, encoded afresh, so that
  what a camera records besides the picture, such as where it was taken, is
  left out. The portal's file can bound how many images and bytes are taken
  from one address and how large each may be.
- The portal takes turns per site rather than per host name, counting
  Wikipedia, Wikidata and Wikimedia Commons as one site, and a site that
  asks it to wait (429 or 503 with Retry-After) is asked once more after
  that time, up to a minute.
- Monitoring: the portal runs its search queries and reads its trusted
  feeds on a schedule, every day unless its file says otherwise, and new
  pages are drafted into the inbox with how they were found. Each search
  and feed takes its turn, so that one cannot fill a run. A found page
  judged to be about no work, or one that could not be read and was
  dismissed, is not found again, though a curator may still submit it. The
  new
  "Monitoring" page shows what the portal looks at and its latest runs,
  and can start a run at once.
- "Find sources" on an entry's page searches the web for the entry's title
  and other names, a Japanese name in Japanese, and drafts the new pages it
  finds.
- Searching uses the Brave Search API, behind an interface for other
  providers, with its key in `MINIPORTALS_SEARCH_API_KEY`. A found page that
  drafting judges to be about no work is left out of the inbox and not
  proposed again, and pages already linked, waiting or reviewed are not
  read again.
- Searching and drafting what was found are paid within a monitoring limit
  of the monthly budget, half of it unless the portal's file sets it, so
  that what a curator submits can still be drafted when monitoring has
  spent its share.
- A "Health" page for curators: how many entries, links and published
  images the catalog has, how much waits for review, and which entries have
  no link yet.
- Discarding an entry that turns out wrong, with a reason: it is hidden from
  the public site and its news with its links and images, and kept, so that
  seeding, monitoring and drafting do not propose it again. A page drafted
  about it is left out when a search found it, and waits for no entry when
  a curator submitted it. The Health page lists discarded entries, and an
  entry's page restores it.
- Link checking: every published link is checked in the background, every
  30 days unless the portal's file sets `links.every_days`. A link that
  fails is checked again a day later and is dead when it fails twice in a
  row; the public site then sends readers to its archived copy on the
  Wayback Machine, when there is one, and the Health page lists it. Sites
  that refuse robots, and pages robots.txt keeps robots from, are not
  counted as dead. An entry's page shows what each link's last check found.
  Work a curator asks for, such as research, stops a batch of checks and
  goes first.
- Merging duplicates: the Health page pairs entries that share a name, in
  any spelling or width, and merges one into the other or records that
  they are not the same; an entry's page merges it into any other. The
  entry kept takes the other's links, images, names and what it lacked of
  type, year, post and Wikidata item, and the merged entry's address leads
  to it.
- Two pages about the same new work propose it once: drafting matches a new
  work's names against the entries and the new entries waiting for review,
  and a page about a waiting one is proposed as a link for it, given its
  entry when the new entry is approved. A proposed entry that shares a name
  with an entry is flagged on the New entries page.
- Verification, for curators only: an entry from seeding or drafting starts
  unverified until a curator confirms it on its page; one a curator adds by
  hand is verified. The Health page counts verified entries and lists the
  unverified ones, oldest first.
- Researching an entry: the model reads the entry's links again and writes
  a précis of what they agree on, where they disagree with the entry and
  what it lacks, each claim citing its page, and suggests corrections to the
  title, year or type, which a curator applies or not. Every précis is kept
  with the pages it was read from. Research also finds sources, and is paid
  for within a new curation limit of the monthly budget.
- Researching a selection of unverified entries from the Health page, which
  shows the most it can cost before it starts.
- Drafting posts: the model drafts or extends an entry's post from its
  précis and pages, optionally following an instruction, with each claim
  linking its page. The draft is shown as a diff against the post and
  changes nothing until approved. Posts can be drafted for a selection of
  entries from the Entries page, after seeing the cost.
- Pages that changed: checking a link reads its page again when its
  annotation or its entry's post was drafted from it, and the Health page
  and the entry's page flag links whose page changed since. The curator
  redrafts what changed, or records that it still holds. A page read again
  unchanged is not stored again.
- Redrafting annotations: the model redrafts a link's annotation from its
  page as it reads now, shown as a diff against the annotation and changing
  nothing until approved, for one link or, after seeing the cost, for the
  links of chosen entries. The Health page lists the entries with drafts
  waiting for review.

### Security

- Built with Go 1.27.5 and `golang.org/x/net` v0.64.0, which fix excessive
  CPU use on long, invalid hostnames (GO-2026-7051) and in HTTP/2 trailer
  handling (GO-2026-7052).
