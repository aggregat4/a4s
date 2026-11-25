# Notes prototype

A clickable design reference for Notes, not production code. It shows the
agreed layout and interactions from [`../specs/notes-spec.md`](../specs/notes-spec.md)
§9: search, the date-grouped list, the tag tree, Inbox triage, capture, and
the always-editable styled Markdown editor, in the Tasklists look.

Open `index.html` in a browser, or serve the folder:

```bash
python3 -m http.server 8765 --directory apps/notes/prototype
```

Keyboard: `/` search, `n` new note, `i` Inbox, `j`/`k` move, and in the
Inbox `1`–`5` apply a suggested tag, `t` type a tag, `s` skip.

Not shown in the prototype, but part of the design in the spec: the search
scope chip, "Recently edited" order, sync status, File without tag in triage,
note date correction, Trash, and the shortcuts dialog.

## Data

- `sample-notes.js` holds made-up notes; titles and tags live in the text, as
  in the real app.
- To try it with a real Obsidian vault, run
  `node extract-vault.mjs <vault-dir> [--exclude Folder,Folder]`. It writes
  `notes-data.local.js`, which the page loads instead of the samples, and
  prints a short version of the pre-import report. That file holds real note
  text and is git-ignored.
- Notes you add or edit are kept in the browser's `localStorage` only.

## Files

- `index.html`, `app.js` — the page and its interactions.
- `core.js` — note store, search ranking, tag tree and suggestions, editor.
- `base.css` — layout and components; `tasklists-look.css` — Tasklists values
  on top.
- `screenshots/` — the design at desktop, narrow desktop and phone widths,
  taken with the sample notes.
