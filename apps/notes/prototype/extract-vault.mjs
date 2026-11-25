// Turns an Obsidian vault into notes-data.local.js so the prototype shows real
// notes instead of the samples. The output contains note text: it is
// git-ignored and must never be committed.
//
//   node extract-vault.mjs <vault-dir> [--exclude Medical,Addresses] [--inbox _INBOX]
//
// It follows the import rules in ../specs/notes-spec.md §10 in simplified form
// and prints a short version of the pre-import report.
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const args = process.argv.slice(2);
const vault = args.find(a => !a.startsWith('--') && !['--exclude', '--inbox'].includes(args[args.indexOf(a) - 1]));
const option = name => { const i = args.indexOf(name); return i >= 0 ? args[i + 1] : null; };
if (!vault) {
  console.error('usage: node extract-vault.mjs <vault-dir> [--exclude A,B] [--inbox _INBOX]');
  process.exit(1);
}
const exclude = new Set((option('--exclude') || '').split(',').filter(Boolean));
const inboxFolder = option('--inbox') || '_INBOX';
const out = path.join(path.dirname(fileURLToPath(import.meta.url)), 'notes-data.local.js');

const slug = s => s.toLowerCase().replace(/^_+/, '').replace(/[^\p{L}\p{N}]+/gu, '-').replace(/^-|-$/g, '');

const files = [];
const walk = dir => {
  for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
    if (e.name.startsWith('.') || exclude.has(e.name)) continue;
    const p = path.join(dir, e.name);
    if (e.isDirectory()) walk(p);
    else if (e.name.endsWith('.md')) files.push(p);
  }
};
walk(vault);

const report = { frontMatter: {}, dates: { frontMatter: 0, fileName: 0, fileTime: 0 }, wikilinks: 0, notesWithWikilinks: 0, embeds: 0, empty: 0 };

const notes = files.map((p, i) => {
  let raw = fs.readFileSync(p, 'utf8');
  const st = fs.statSync(p);
  const fm = {};
  const m = raw.match(/^---\n([\s\S]*?)\n---\n?/);
  if (m) {
    for (const line of m[1].split('\n')) {
      const k = line.match(/^([\w-]+):\s*(.*)$/);
      if (!k) continue;
      fm[k[1]] = k[2].replace(/^["']|["']$/g, '');
      report.frontMatter[k[1]] = (report.frontMatter[k[1]] || 0) + 1;
    }
    raw = raw.slice(m[0].length);
  }
  const rel = path.relative(vault, p);
  const dirs = path.dirname(rel) === '.' ? [] : path.dirname(rel).split(path.sep);
  const base = path.basename(p, '.md');

  let created;
  const dm = base.match(/^(\d{4})-?(\d{2})-?(\d{2})[ -]?/);
  // front-matter dates: ISO 8601, or the compact form 20210510T173233 (with an
  // optional suffix such as _edited) that older notes use
  const compact = (fm.date || '').match(/^(\d{4})(\d{2})(\d{2})T(\d{2})(\d{2})(\d{2})/);
  if (compact) { const [, y, mo, d, h, mi, s] = compact; created = new Date(`${y}-${mo}-${d}T${h}:${mi}:${s}`); report.dates.frontMatter++; }
  else if (fm.date && !isNaN(Date.parse(fm.date))) { created = new Date(fm.date); report.dates.frontMatter++; }
  else if (dm) { created = new Date(`${dm[1]}-${dm[2]}-${dm[3]}T09:00:00`); report.dates.fileName++; }
  else { created = st.birthtime < st.mtime ? st.birthtime : st.mtime; report.dates.fileTime++; }

  const links = (raw.match(/(?<!!)\[\[[^\]]+\]\]/g) || []).length;
  report.wikilinks += links;
  if (links) report.notesWithWikilinks++;
  report.embeds += (raw.match(/!\[\[[^\]]+\]\]|!\[[^\]]*\]\([^)]+\)/g) || []).length;
  if (!raw.trim()) report.empty++;

  const title = (fm.title || base.replace(/^\d{4}-?\d{2}-?\d{2}[ -]?/, '').replace(/-[A-Za-z0-9_-]{8,12}$/, '') || base).trim();
  const tags = dirs[0] === inboxFolder || !dirs.length ? [] : [dirs.map(slug).join('/')];
  if (raw.length > 6000) raw = raw.slice(0, 6000) + '\n\n…';
  return {
    id: 'vault-' + i, title, body: raw.trim(), tags,
    created: created.toISOString(), modified: st.mtime.toISOString(), device: 'import',
  };
}).filter(n => n.body || n.title).sort((a, b) => b.created.localeCompare(a.created));

fs.writeFileSync(out, 'window.NOTES = ' + JSON.stringify(notes) + ';\n');

const tagCounts = {};
notes.forEach(n => n.tags.forEach(t => { tagCounts[t] = (tagCounts[t] || 0) + 1; }));
console.log(`${notes.length} notes written to ${path.basename(out)} (${(fs.statSync(out).size / 1024) | 0} KB)`);
console.log(`untagged (inbox): ${notes.filter(n => !n.tags.length).length}, folder tags: ${Object.keys(tagCounts).length}`);
console.log('creation dates from:', report.dates);
console.log('front-matter keys:', report.frontMatter);
console.log(`wikilinks: ${report.wikilinks} in ${report.notesWithWikilinks} notes, embeds: ${report.embeds}, empty notes: ${report.empty}`);
