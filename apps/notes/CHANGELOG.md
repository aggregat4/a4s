# Changelog

All notable changes to A4 Notes are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

Release notes for a tag are taken from the matching version section, so the
`Unreleased` section is renamed to the release version when a release is cut.

## [Unreleased]

## [v1.6.0] - 2027-01-02

### Changed

- An open note shows its text with little around it. Its date is always in
  view, and Attach, Details and Write are in a bar at the top that stays while
  you scroll. Tags, time zone, device, word count and Move to Trash are behind
  Details; on wide screens they always show beside the note.
- Open link shows at the bottom of the note while the cursor is in a link.

### Fixed

- Moving the cursor up in a long note no longer hides it under the controls at
  the top.

## [v1.5.0] - 2027-01-01

### Added

- Writer mode: the open note alone, in larger text. While you type, only the
  text shows, the paragraph you are writing stays bright and its line stays near
  the middle of the screen. Moving the pointer, scrolling or touching brings back
  one line of controls, with the word count and a choice of typeface and of what
  stays bright. Open it with Write beside the note, `w`, or Ctrl+Shift+Enter
  (⌘⇧Enter) while typing; leave it with Escape, Back or, on phones, Done.

## [v1.4.0] - 2026-12-30

### Added

- The app turns on Trusted Types: the browser refuses text that a script tries
  to use as markup or code, as another defence against malicious notes.

### Fixed

- The server refuses to start with the example text of the environment template
  as its `NOTES_SESSION_KEY`. Anyone who knew it could forge a session.
- Audio and video files play in their preview. The browser refused to load them.
- Enter and Escape pressed for an input method, as when typing Japanese or
  Chinese, no longer leave the search or stop renaming a tag.

## [v1.3.1] - 2026-12-25

### Fixed

- An OpenID Provider that cannot be reached at start is reported as an error
  message, instead of a crash.
- A change is on disk before the server confirms it, so a power failure no longer
  undoes the last ones.
- The cookie that belongs to a sign-in in progress is sent over HTTPS only, like
  the session cookie.

## [v1.3.0] - 2026-12-24

### Changed

- You stay signed in while you use the app. The session ends after 30 days
  without use; before, it ended 30 days after signing in.

### Fixed

- Signing in no longer ends on a bare "Unauthorized" page when it takes longer
  than 5 minutes: there is an hour, and a failed attempt offers to try again.
  Several tabs can sign in at the same time and each return to their page.
- An upgrade that fails while it changes the database leaves the database as it
  was, so it can be tried again. Before, a half-finished step made every later
  start fail.

### Security

- After signing in, users always stay on this site. Before, a link to it with
  two slashes in front of another site's name led there after the sign-in.

## [v1.2.4] - 2026-12-20

### Changed

- The steps for setting up the sharing Shortcut on iPhone and iPad use
  the names of the Shortcuts app in iOS 26 (Show Content, once Show
  Result), and say where to set the method, header and form.

### Security

- Built with Go 1.27.5, which fixes excessive CPU use on long, invalid
  hostnames (GO-2026-7051) and in HTTP/2 trailer handling (GO-2026-7052),
  excessive memory use when parsing media types (GO-2026-7037), multipart
  headers (GO-2026-7039) and JSON (GO-2026-7038), and wrongly shared HTTP/2
  connections through HTTPS proxies (GO-2026-7049).

## [v1.2.3] - 2026-12-08

### Fixed

- In the app added to the Home Screen on iOS, the top of each column
  starts a little lower, so the blur iOS draws under the status bar no
  longer falls over the search box.

## [v1.2.1] - 2026-12-08

### Fixed

- On iOS, pulling past the top of a list or a note no longer reloads the
  app.
- The browser's bar, and on iOS the status bar, has the page's own color,
  so no grey band fades over the search box. An app added to the Home
  Screen before may keep the old color until it is added again.

## [v1.2.0] - 2026-12-08

### Added

- Settings show which release the app on this device and the server run.

## [v1.1.0] - 2026-12-08

### Changed

- There is no top bar. The sidebar is headed by the wordmark and New note,
  and search heads the list it filters. The open note starts at the top
  with its text; its save status is in its footer, with Attach and Move to
  Trash. Fewer lines frame the page, and none shows under the wordmark with
  display scaling. Where a note has the window, `/` goes back to the list
  to search.
- Search, and the way back from a note on narrow screens, show a shadow
  once something scrolls under them.

## [v1.0.0] - 2026-12-07

### Added

- Notes, a notes app that keeps its notes on the device. New note (`n`, or the
  button in a phone's bottom bar) opens an empty note in the note pane; it is saved once you
  write, and records when, where and on which device it was written. A note
  without tags goes to the Inbox, and a new note left empty leaves nothing
  behind.
- The list of notes is grouped by month and day, in the time zone each note
  was written in, newest or oldest first, or by when it was last edited.
- Search as you type over titles, tags and text, with or without accents
  (`grosse` finds Größe), with `#tag`, `after:`, `before:` and `is:untagged`
  filters. Matches are marked in the list and in the open note.
- The open note is always editable Markdown, styled to read well. Tags are
  written in the text (`#house/garden`) and can also be added and removed
  below the note; a tag added to a note that ends in an unclosed code block
  closes the block first, so the tag is not taken for code. Enter continues a list. Heading and list markers sit in
  the margin, so headings and list items line up with the text, and a long
  list item wraps under its text, not under its marker. Links open with Ctrl- or Cmd-click,
  or with the Open link control when the cursor is in one.
- Images and other files can be added to a note by pasting, dropping or
  the Attach button, up to 16 MB each. Images show below the line that
  embeds them, on every device and offline; other files, such as PDFs, show
  as a box with their name, size and an Open button.
  A note that arrives before its image shows a placeholder until the image
  does.
- A check mark in the top bar shows when an edit is saved, and only once it
  is: faint while edits wait, full once they are saved. Notes open in
  several tabs at once stay in step, and no tab's edit is lost.
- The sidebar lists every tag as a tree, with the number of notes in each
  tag and the tags below it; on a phone it is under Tags. A tag shows its
  notes, a search there stays inside the tag until its chip in the search
  box is removed, and a new note started there is offered the tag. A tag on
  a note opens that tag.
- A tag's view is headed by its own name, with the tags above it as links
  to their views. A tag can be renamed, or moved under another tag, from
  there: Rename… shows how many notes change, and the new name is written
  in all of them, in Trash too, together with the tags below it.
- Notes is a share target on Android and in desktop Chrome and Edge: text,
  links, photos and other files shared from another app become a note in
  the Inbox, offline too.
- On iPhone and iPad, a Shortcut in the share sheet sends text, links,
  photos and other files to the server, with an optional comment, and they
  become a note in the Inbox. Settings make a share token for each device,
  show it once with the steps to set up the Shortcut, and revoke it.
  Restoring the server from a backup revokes every share token.
- Audio and video files attached to a note play in their box, SVG files
  are shown there, and text files show their first lines, with Show all.
- `?`, or Keyboard shortcuts in the sidebar, lists every keyboard shortcut.
  The installed app has a New note shortcut, which opens it at a new note.
- Notes is dark when the system is set to dark mode. Appearance in
  Settings can keep a device light or dark instead, in all its tabs.
- Text is set in the device's own interface font.
- Long tags stay on one line in the tag tree, on notes and in the list,
  cut short with an ellipsis, and show their whole name on hover.
- Move to Trash, below a note, asks first, in place. A note in Trash is
  left out of every list, count, tag and search, except in Trash, where it
  can be found, searched and restored.
- The Inbox is for sorting: it opens at its oldest note, with a tag field,
  Tag & next, File without tag (`f`), Skip (`s`) and Move to Trash (`d`)
  above it, and up to five tags of similar notes to apply with `1`–`5`.
  Each action goes on to the next note.
- A note's date can be changed in its footer, for a note written days
  later or imported with the wrong date. The note is then listed under that
  day, and found by `after:` and `before:` there, until it is set back.
- Remove from all devices, below a note in Trash, asks first and then
  removes the note from every device, together with the attachments no
  other note uses. A device that edited the note offline in the meantime
  brings it back into Trash when it syncs, so no edit is lost.
- Every view has an address: All notes (`/`), the Inbox (`/inbox`), a tag
  (`/tags/house/garden`), Trash (`/trash`), a note (`/notes/…`) and a search
  (`?q=…`). Bookmarks and reloading return to the
  view, Back and Forward move between views, and a search is one step in
  history. A bookmarked note that is not on the device yet says so, and
  opens once it arrives with a sync.
- Notes can be installed as an app and opens without a network connection.
  In a Safari tab on an iPhone or iPad, a hint explains how to add it to the
  Home Screen, where Safari does not clear its notes.
- Export all notes, from Settings, as a zip of Markdown files with front matter (created,
  time zone, device and tags), which opens in Obsidian or any Markdown tool.
  The images and files the notes embed are in an `attachments` folder beside
  them, so their links open; Settings lists any that neither the device nor
  the server has. The server's backup exports them too, and logs the missing
  ones. An export imports back into Notes as it was.
- Import an Obsidian vault, from Settings. A report shows the folders and the tags they
  become, the tags and front-matter fields found, where creation dates come
  from, and links and embeds, before anything is saved. Folders can be left
  out and each field used, kept as text or dropped. Embedded images and
  files (`![[photo.png]]`, `![alt](photo.png)`) are imported as attachments,
  and the report lists their total size and those not found in the vault.
  Importing again skips the notes imported already, adds the embedded files
  of notes imported before without them, and lists those changed in
  Obsidian since.
- Notes sync between devices through the server. Each device keeps working
  without a connection and sends its changes once it is back, and edits
  made to one note on several devices at once all end up in it. A device's
  first sync keeps the notes it already has and adds the account's notes. A
  line at the top says when changes are not synced yet and why.
- Signing in is only needed to sync. A device's notes belong to the account
  that first syncs them; signed in as another account, nothing is synced,
  and the app offers to sign in with the notes' account. Settings show the account, when
  the device last synced, what waits to sync, and whether the browser keeps
  the notes.
- After the server is restored from a backup, each device sends back the
  notes and edits it has that the server lost, edits the server had
  already received included.
- `notes backup` writes a consistent copy of the server's database and
  every user's notes as Markdown, and `notes new-generations` prepares a
  restored database so that devices send back what it lacks.
  `deploy/notes-backups.md` describes backing up and restoring.
