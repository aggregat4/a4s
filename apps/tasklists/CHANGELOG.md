# Changelog

All notable changes to A4 Tasklists are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

Release notes for a tag are taken from the matching version section, so the
`Unreleased` section is renamed to the release version when a release is cut.

## [Unreleased]

## [v2.1.0] - 2026-12-30

### Added

- The app turns on Trusted Types: the browser refuses text that a script tries
  to use as markup or code, except for the highlighting of task text.

### Fixed

- The server refuses to start with the example text of the environment template
  as its `TASKLISTS_SESSION_KEY`. Anyone who knew it could forge a session.
- After an update, the first page no longer runs the previous version's script.
- Enter and Escape pressed for an input method, as when typing Japanese or
  Chinese, no longer split the task, save the list title, or close the search or
  a note.
- A new list shows in the sidebar only once it is saved. It showed a moment
  earlier, and leaving the page in that moment lost it.

## [v2.0.0] - 2026-12-25

### Changed

- The settings that began with `SERVER_` begin with `TASKLISTS_`, and
  `SERVER_DEV_USER_ID` is `TASKLISTS_DEV_USER`. The server does not start with
  the old names; `deploy/migrations/standard-env.sh` moves the settings of an
  installed server.
- Without a configured path, the database is `data/tasklists.db`.

### Fixed

- An OpenID Provider that cannot be reached at start is reported as an error
  message, instead of a crash.
- Every database connection that only reads now waits up to 5 seconds for a
  busy database and refuses to write. Before, only the first one did.
- A change is on disk before the server confirms it, so a power failure no longer
  undoes the last ones.
- The cookie that belongs to a sign-in in progress is sent over HTTPS only, like
  the session cookie.

## [v1.12.0] - 2026-12-24

### Added

- "Sign out" under Options. The lists stay in the browser, and changes that were
  not sent yet are sent after the next sign-in with the same account.

### Changed

- You stay signed in while you use the app. The session ends after 30 days
  without use; before, it ended 30 days after signing in.

### Fixed

- Signing in no longer ends on a bare "Unauthorized" page when it takes longer
  than 5 minutes: there is an hour, and a failed attempt offers to try again.
  Several tabs can sign in at the same time and each return to their page.
- Several people can use Tasklists in one browser. Each account has its own
  lists there. Before, the next person saw the lists of the previous one instead
  of their own, and nothing was synced.
- A search no longer disappears while you type it when a change arrives at the
  same moment, for example from another device. Escape right after typing
  clears the search for good.
- Stopping or updating the server lets running requests finish. Before, it cut
  them off.

### Security

- The server refuses requests over 16 MiB, closes connections that stay slow or
  silent, and tells the browser to run only the app's own scripts and not to
  show the app inside other sites.
- After signing in, users always stay on this site. Before, a link to it with
  two slashes in front of another site's name led there after the sign-in.

## [v1.11.0] - 2026-12-20

### Added

- Tasklists is dark when the system is set to dark mode.

### Changed

- Text is set in the device's own interface font (SF on Apple devices,
  Segoe UI on Windows, Roboto on Android) instead of Inter, which was only
  used where it happened to be installed.

### Fixed

- The last letter of the Tasklists wordmark is no longer cut off at some
  zoom levels.
- Changes made in two tabs of the same browser all reach your other devices.
  The tabs shared one sync identity, so when both changed a list before
  seeing each other's change, the server took the second change for the
  first and dropped it. Each tab is now a client of its own, and so is each
  page load, which also covers a browser that lost its saved lists but not
  its identity.
- Changes made in one tab are no longer lost when another tab of the same
  browser saves before it has them. Each tab saved its whole copy of a list
  and of the changes waiting to be sent, so the tab that saved last erased
  the other tab's change, for good if it had not been sent yet, as while
  offline. Tabs now add to what is saved instead, and each tab shows the
  changes the others make right away, also offline.

### Security

- Built with Go 1.27.5, which fixes excessive CPU use on long, invalid
  hostnames (GO-2026-7051) and in HTTP/2 trailer handling (GO-2026-7052),
  excessive memory use when parsing media types (GO-2026-7037), multipart
  headers (GO-2026-7039) and JSON (GO-2026-7038), and wrongly shared HTTP/2
  connections through HTTPS proxies (GO-2026-7049).

## [v1.10.0] - 2026-11-21

### Changed

- The desktop sidebar shows a larger two-tone Tasklists wordmark with a grainy
  ink texture.

### Fixed

- Redo brings back a task, or moves it back, also after another device moved
  the tasks around it past each other. Before, the redo did nothing.

### Security

- Cross-origin requests are rejected with Go's `http.CrossOriginProtection`,
  which uses the browser's `Sec-Fetch-Site` header and otherwise compares
  `Origin` with `Host`, including the port. A request from another port on
  the same host is now rejected, and the client-controlled
  `X-Forwarded-Host` header is no longer trusted.
- Built with Go 1.27.4, which fixes an HTTP/1 server crash caused by a race
  in `net/http` (GO-2026-6859).

## [v1.9.2] - 2026-11-01

### Fixed

- Saving keeps working after a sync request is cut off partway through, for
  example when a device goes offline mid-save. Before, every later save
  failed until the server restarted.

## [v1.9.1] - 2026-11-01

### Fixed

- A failed save shows its message in a red box above the list title instead
  of squeezing the title and buttons aside.
- A note that matches a search keeps its line breaks and spacing.
- Tags and contexts in a done task are greyed out like the rest of its text.
- The list buttons in the sidebar show a focus ring when reached with the
  keyboard.
- The note dot no longer shows a dark square when hovered.

### Security

- Built with Go 1.27.3, which distrusts compromised intermediate
  certificates in `crypto/x509` (GO-2026-6809).

## [v1.9.0] - 2026-10-17

### Changed

- On phones the list title is a button that opens the lists and the options
  below it, so the screen starts with the list instead of the sidebar.
  Picking a list, tapping outside or Escape closes them again. The title
  stays at the top while the tasks scroll.
- On phones the search button at the top right opens the search field in a
  row under the title. The row stays open while there is a search; Escape or
  the search button clears the search and closes it.
- On phones the bottom toolbar buttons are as tall as the other buttons.
- On phones the title bar at the top shows a shadow while tasks are scrolled
  under it, like the toolbar at the bottom.
- The Options buttons are a two-by-two grid: adding and deleting lists on the
  left, export and import on the right.
- The list is renamed with the pencil next to its title, which is now a
  button. On wider screens clicking the title still renames it too.
- The connection dot in the Options row is replaced by a line under the list
  title, "Offline. Changes are saved on this device.", shown only while
  changes are not reaching the server and after a two-second grace period.
  It also says "Can’t reach the server" as soon as the server goes away, not
  only once saving a change fails.

## [v1.8.1] - 2026-10-16

### Fixed

- A task dragged up in a list goes where it is dropped, also when completed
  tasks that "Show done" hides are in between. It stopped short of them.

## [v1.8.0] - 2026-10-15

### Changed

- When another device changes the task being edited, the cursor stays where
  it was instead of jumping to the end.

### Fixed

- Backspace at the start of a task joins it to the task above in view, also
  when completed tasks that "Show done" hides are in between. It did nothing.
- A list dropped in the sidebar shows its drop animation; another list
  showed it. On a slow device, that list could still be moving when it was
  dragged next, and the drag did not start.
- A change made just as the sync server could be reached again is sent to
  other devices. It could be left out of what this device sends, for good.
- On a slow device, the sidebar keeps showing a list's new name while it is
  saved, and a list where it was dragged. It went back through the names
  typed before, or to the list's earlier place, as earlier changes were saved.
- A task that another device deleted while it was being edited shows that
  device's changes again once undo or redo brings it back. It kept showing
  the text it had when it was deleted.
- A new list shows its name right away. On a slow device it briefly showed
  as "Untitled List".
- Deleting a task with its Delete button continues with the next task in
  view. It could open a done task that "Show done" hides, and show it.
- The task being edited can be moved with the keyboard after another device
  ticked it off. It stayed in view while edited, but did not move.
- A task brought back by undo or redo stays after a reload, and every device
  keeps it. Reapplying its earlier deletion removed it again, depending on
  the order in which a device received the changes.
- An edit made right after another device changed the task being edited is
  saved. When it made the text what it was before that change, it was not
  saved, and the other device kept its version.
- The task being edited stays in edit when another device moves it. It kept
  the focus but could no longer be edited, so what was typed next was lost.
- Spaces in tasks and list titles are shown and saved as typed. Spaces at the
  start or end of a task disappeared from view, the cursor could not be placed
  after them, and a trailing space was saved as a no-break space, so undoing
  a second word left that space behind.
- Deleting the last character of a task leaves it empty, so Backspace deletes
  it. The browser's placeholder for an empty line was turned into a space and
  saved, which made the task look empty but impossible to delete with
  Backspace.
- A list no longer briefly shows an older state while its changes are being
  saved. On slow devices a deleted task could reappear for a moment, and the
  task being edited could lose the cursor, so the next Backspace or click
  went nowhere and an empty task seemed impossible to delete.
- Undoing the deletion of a task restores its note as well.
- Undo keeps working after undoing the deletion of a list: the restored list
  keeps each task's position, so undoing an earlier move of one of its tasks
  puts it back in the right place.
- A list that is deleted and then restored with undo looks the same on every
  device. Deleting a list now only hides it, keeping its tasks and history, so
  undo shows it again exactly as it was instead of rebuilding it; a device
  that had reloaded in between could show an old title or miss later changes.
- Typing that pauses for more than a second is a separate undo step even on a
  slow device. Whether edits merge into one undo step was decided when they
  were saved instead of when they were made, so a burst of delayed saves could
  merge keystrokes, or list renames, that were seconds apart.

## [v1.7.1] - 2026-10-07

### Fixed

- Backspace no longer reaches tasks hidden by "Show done" or the search.
  Deleting an empty task above hidden completed tasks put the cursor inside a
  completed task and showed it, and Backspace at the start of a task below
  them merged it into the hidden completed task. The cursor now moves to the
  visible task above.

## [v1.7.0] - 2026-10-06

### Added

- Undo and redo buttons. On wide screens they sit next to the app title in the
  sidebar. On phones a toolbar at the bottom of the screen holds undo, redo,
  "Show done" and "Add" for the current list, within reach of the thumb, and
  shows a shadow while more tasks are hidden below it.
- Links in tasks open in a new tab. Tags (#tag) and contexts (@context) in
  tasks are clickable: clicking one adds it to the search, so each one clicked
  narrows the results further, and clicking it again removes it.
- The search is part of the URL, so it survives a reload, can be bookmarked,
  and the browser's back and forward buttons step through searches made by
  clicking tags and contexts.

### Fixed

- Splitting a task with Enter or joining two with Backspace right after typing
  no longer saves the wrong text on slow devices: the split-off text was saved
  twice, the joined text could be lost, and undo reverted a keystroke instead
  of the split.
- Deleting or moving a task right after typing waits for the typed text to be
  saved first. On slow devices, undoing such a delete reverted a keystroke
  instead and restored the task with only part of its text.
- Undo always reverts the last change you made. Changes are saved one at a
  time in the order you make them; on slow devices an undo pressed while a
  change was still saving could revert an earlier change instead.
- Ctrl+Z right after ticking a task off undoes it; it was ignored while the
  checkbox had focus. A tick that is undone or changed on another device now
  also updates a checkbox you clicked before.
- Reloading the page keeps the selected list instead of returning to the first
  list. The selected list is part of the URL, so a list can be bookmarked and
  the browser's back and forward buttons move between the lists you opened.
- Pasting formatted text, such as text copied from a web page, into a task or
  a list title inserts it as plain text on one line instead of keeping its
  formatting and running separate lines together.
- Clearing a list title and typing a new one no longer ends editing and
  restores the old title.
- Adding or editing a task no longer makes its text flash empty while the
  change is still being saved. A stale snapshot could replace the text with
  nothing until the save landed.

## [v1.6.2] - 2026-10-03

### Fixed

- Scrolling the list on a touch screen no longer starts editing the task under
  the finger and opens the on-screen keyboard. Tapping a task still edits it.

## [v1.6.1] - 2026-09-27

### Fixed

- Version the service worker cache per release so a deployment installs a fresh
  cache instead of continuing to serve the previous app shell.

### Changed

- Refresh the app icon and theme color, and respect the device safe area on
  mobile.

## [v1.6.0] - 2026-09-27

### Added

- Show the service and client versions in the Options disclosure. The service
  version comes from a dedicated authenticated endpoint, while the client
  version is embedded at build time so a service-worker-cached UI can be
  compared against the running server.

## [v1.5.5] - 2026-09-27

### Fixed

- Update other clients immediately after a snapshot is imported on one device.
  The server now notifies connected clients, and each client checks for a
  replaced dataset on startup because a stale generation key prevents its event
  stream from opening.
- Report when an imported snapshot was applied only on this device because sync
  is unavailable, instead of silently leaving other devices unchanged.

## [v1.5.4] - 2026-09-27

### Fixed

- Converge concurrent edits to the same task: content and position now carry
  independent write markers, so completing a task and moving it on different
  clients no longer suppress each other. Per-field versions are persisted and
  restored with the snapshot.
- Order tasks that share a position deterministically by id, so clients agree
  on the order regardless of the order in which concurrent inserts arrive.
- Keep offline edits in the durable outbox before an edit is reported as saved,
  so pending changes survive a client restart.
- Retry a remote operation or snapshot that fails to apply instead of advancing
  the pull cursor or discarding the current dataset, so no remote change is
  skipped.

## [v1.5.3] - 2026-09-25

### Fixed

- Fix task moves and list reorders not converging between clients that edited
  offline. Concurrent writes are now ordered deterministically by
  `(clock, actor)`, and a client no longer skips a concurrent operation when
  its own push advances the sync cursor past it.
- Add new lists after the last list instead of at a shared midpoint, which made
  them collide with the first list.
- Keep newly added tasks at the top of a list when an existing item's position
  begins with a digit-zero component.

## [v1.5.2] - 2026-09-20

### Fixed

- Create a new session when an existing session cookie cannot be validated.

## [v1.5.1] - 2026-09-20

### Fixed

- Let the browser handle OIDC navigations instead of intercepting them in the
  service worker.

## [v1.5.0] - 2026-09-20

### Fixed

- Revalidate the app shell in the service worker.
- Gate only the app document behind OIDC so static assets stay public.
- Fix focusing in the shortcuts dialog and improve server-sent events error
  handling.

### Changed

- Migrate Tasklists into the root Go module and pnpm workspace.
- Add root monorepo CI and unified release packaging.
- Normalize the Tasklists executable name and add canonical Debian packaging
  configuration.

## [v1.4.0] - 2026-07-04

### Added

- Swipe motion on task items driven by pointer events.
