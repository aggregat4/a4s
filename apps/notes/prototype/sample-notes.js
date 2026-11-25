// Made-up sample notes for the Notes prototype. Titles and tags live in the
// text, as in the real app; core.js derives them. To try the prototype with a
// real Obsidian vault instead, run extract-vault.mjs (see README.md).
window.NOTES = [
  {
    created: '2026-11-24T08:12:00+01:00', device: 'phone',
    body: `# Buy a garden hose

The old one cracked at the tap. Look for 25 m, kink-resistant.

#house/garden`,
  },
  {
    created: '2026-11-23T21:40:00+01:00', device: 'laptop',
    body: `# Caddy reverse proxy for the new services

- one site block per service
- \`reverse_proxy localhost:8080\`
- certificates are automatic, no certbot needed

\`\`\`
notes.example.org {
  reverse_proxy localhost:8094
}
\`\`\`

#sysadmin/servers`,
  },
  {
    created: '2026-11-22T19:05:00+01:00', device: 'tablet',
    body: `# Watchlist

1. Slow Horses, season 4
2. Andor, rewatch before season 2
3. The Bear

#movies-and-tv`,
  },
  {
    created: '2026-11-20T12:30:00+01:00', device: 'phone',
    body: `Call the dentist about the follow-up appointment`,
  },
  {
    created: '2026-11-18T07:55:00+01:00', device: 'phone',
    body: `Idea: a tiny CLI that prints the week's calendar in the terminal`,
  },
  {
    created: '2026-11-15T16:20:00+01:00', device: 'desktop',
    body: `# Sourdough, 75% hydration

- 500 g flour, 375 g water, 100 g starter, 10 g salt
- autolyse 1 h, then four stretch-and-folds
- cold retard overnight, bake 250 °C covered 20 min, uncovered 25 min

#recipes/bread`,
  },
  {
    created: '2026-11-12T09:10:00+01:00', device: 'laptop',
    body: `# Notes app: inbox triage

Tag suggestions come from similar notes. Keys 1–5 apply a suggestion.
Open question: should skipped notes come back last?

#projects/notes`,
  },
  {
    created: '2026-11-08T22:45:00+01:00', device: 'desktop',
    body: `# Move Steam and Rust caches to /data

Keep large generated files under \`/data/dev-tmp\`.

\`\`\`bash
findmnt -M /data -o TARGET,SOURCE,FSTYPE,OPTIONS
df -h /data
\`\`\`

#sysadmin/linux`,
  },
  {
    created: '2026-11-02T18:00:00+01:00', device: 'phone',
    body: `https://example.org/articles/local-first-software`,
  },
  {
    created: '2026-10-28T14:15:00+01:00', device: 'laptop',
    body: `# KDE panel colours

The theme uses #F0C674 for highlights and #C5C8C6 for text. Hex colours like
these are not tags.

#sysadmin/kde`,
  },
  {
    created: '2026-10-21T20:30:00+02:00', device: 'tablet',
    body: `# Größe der Regale im Keller

Breite 1,20 m, Tiefe 40 cm. Tags can use any letters: #haus/keller`,
  },
  {
    created: '2026-10-14T11:00:00+02:00', device: 'desktop',
    body: `# Elden Ring: build notes

- Strength/faith, 40 vigor before NG+
- **Don't** skip the Haligtree

#games/elden-ring`,
  },
  {
    created: '2026-10-03T08:40:00+02:00', device: 'phone',
    body: `# Running: interval plan

> Easy week first, then 6 × 400 m.

- [x] Tuesday easy 5 km
- [ ] Thursday intervals
- [ ] Sunday long run

#exercise`,
  },
  {
    created: '2026-09-26T17:25:00+02:00', device: 'laptop',
    body: `# Blog idea: why I stopped using folders

Tags with hierarchy give the same tree, but a note can sit in two places.

#blog-ideas`,
  },
  {
    created: '2026-09-19T10:05:00+02:00', device: 'desktop',
    body: `# Hetzner: new server checklist

1. Debian, SSH key only
2. ufw: 22, 80, 443
3. unattended-upgrades
4. restic backups to the storage box

#sysadmin/servers #checklists`,
  },
  {
    created: '2026-09-07T13:50:00+02:00', device: 'phone',
    body: `Ask about the parking permit renewal`,
  },
  {
    created: '2026-08-30T19:30:00+02:00', device: 'tablet',
    body: `# Negroni variations

- Boulevardier: bourbon instead of gin
- Negroni sbagliato: prosecco instead of gin

#recipes/drinks`,
  },
  {
    created: '2026-08-14T09:00:00+02:00', device: 'laptop',
    body: `# Trip to Lisbon

- Tram 28 early in the morning
- Time Out Market for lunch
- Day trip to Sintra

#travel/2026`,
  },
  {
    created: '2026-07-22T21:10:00+02:00', device: 'desktop',
    body: `# Go: table-driven tests

Use \`t.Run(tc.name, ...)\` so failures name the case. Keep the cases close to
the test.

#programming/go`,
  },
  {
    created: '2026-07-03T07:30:00+02:00', device: 'phone',
    body: `Remember: plant tomatoes earlier next year, mid April indoors`,
  },
  {
    created: '2026-06-18T16:45:00+02:00', device: 'laptop',
    body: `# RSS grid: ideas

- mark all as read per column
- keyboard navigation between columns

#projects/rssgrid`,
  },
  {
    created: '2026-05-29T12:00:00+02:00', device: 'desktop',
    body: `# Book notes: The Pragmatic Programmer

- Don't live with broken windows
- Tracer bullets: get something working end to end early

#reading`,
  },
  {
    created: '2026-04-11T10:20:00+02:00', device: 'tablet',
    body: `# Bathroom renovation quotes

| Company | Price |
|---|---|
| A | 9,800 € |
| B | 11,200 € |

#house/renovation`,
  },
  {
    created: '2026-03-02T08:15:00+01:00', device: 'phone',
    body: `Gift idea for Anna: a good chef's knife`,
  },
  {
    created: '2026-01-17T20:00:00+01:00', device: 'desktop',
    body: `# git: undo the last commit but keep the changes

\`\`\`bash
git reset --soft HEAD~1
\`\`\`

#sysadmin/git #programming`,
  },
  {
    created: '2025-12-24T15:30:00+01:00', device: 'laptop',
    body: `# Christmas dinner plan

- Starter: soup
- Main: roast with root vegetables
- Dessert: tiramisu

#recipes`,
  },
  {
    created: '2025-11-05T09:45:00+01:00', device: 'desktop',
    body: `# Stable Diffusion settings that worked

Sampler DPM++ 2M, 30 steps, CFG 6.

#ai/image`,
  },
  {
    created: '2025-09-12T18:20:00+02:00', device: 'phone',
    body: `Look into a standing desk for the home office`,
  },
  {
    created: '2025-06-01T11:11:00+02:00', device: 'laptop',
    body: `# Journal: first day of summer break

Long walk by the river, finished the book, cooked dinner outside.

#journal`,
  },
  {
    created: '2025-02-14T08:00:00+01:00', device: 'desktop',
    body: `# Restic backup to the storage box

\`\`\`bash
restic -r sftp:storagebox:/backups backup /home --exclude-caches
\`\`\`

#sysadmin/servers #sysadmin/backup`,
  },
].map((n, i) => ({ id: 'sample-' + i, modified: n.created, ...n }));
