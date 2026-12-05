import test from "node:test";
import assert from "node:assert/strict";
import { listNotes, parseQuery, snippet, inInbox, type ListOptions } from "../../../src/domain/query.js";
import { SearchIndex } from "../../../src/domain/search.js";
import { derive, DERIVATION_VERSION } from "../../../src/domain/derive.js";
import type { NoteRow } from "../../../src/storage/note-store.js";

function row(noteId: string, text: string, createdAt: string, extra: Partial<NoteRow> = {}): NoteRow {
  return {
    noteId,
    text,
    ...derive(text),
    metadata: { createdAt, timeZone: "Europe/Brussels", device: "desktop", source: "typed", context: "all" },
    noteDate: null,
    filed: false,
    trashed: false,
    modifiedAt: createdAt,
    revision: 1,
    derivationVersion: DERIVATION_VERSION,
    ...extra,
  };
}

const rows = [
  row("a", "Garden hose\n#house/garden", "2026-11-24T08:12:00+01:00"),
  row("b", "Server list\n#sysadmin/servers", "2026-11-23T21:40:00+01:00"),
  row("c", "Untagged thought", "2026-10-02T00:30:00+02:00"),
  row("d", "Old hose note #house", "2025-01-01T10:00:00+01:00", { trashed: true }),
  row("e", "Filed away", "2026-11-25T10:00:00+01:00", { filed: true }),
];
const index = new SearchIndex();
for (const r of rows) index.update({ id: r.noteId, title: r.title, tags: r.tags, text: r.text });
const opts: ListOptions = { order: "newest", now: Date.parse("2026-12-01T00:00:00Z"), opened: new Map<string, number>() };
const ids = (q: string, o: Partial<ListOptions> = {}) => listNotes(rows, index, parseQuery(q), { ...opts, ...o }).map((l) => l.row.noteId);

test("queries parse words and inline filters", () => {
  assert.deepEqual(parseQuery("Hose #House/ after:2026-11 before:2027 is:untagged is:filed is:trashed"), {
    terms: ["hose"],
    tags: ["house"],
    after: "2026-11",
    before: "2027",
    untagged: true,
    filed: true,
    trashed: true,
  });
  assert.deepEqual(parseQuery("after:soon").terms, ["after", "soon"]);
});

test("without words, notes are listed by note date, trashed ones only in Trash", () => {
  assert.deepEqual(ids(""), ["e", "a", "b", "c"]);
  assert.deepEqual(ids("", { order: "oldest" }), ["c", "b", "a", "e"]);
  assert.deepEqual(ids("", { trash: true }), ["d"]);
  assert.deepEqual(ids("is:trashed"), ["d"]);
});

test("a tag filter includes descendants", () => {
  assert.deepEqual(ids("#house"), ["a"]);
  assert.deepEqual(ids("#sysadmin"), ["b"]);
  assert.deepEqual(ids("#sys"), []);
});

test("date filters use the day the note was written in its own time zone", () => {
  // c was written at 00:30 on 2 October in UTC+2, which is 1 October in UTC.
  assert.deepEqual(ids("after:2026-10-01"), ["e", "a", "b", "c"]);
  assert.deepEqual(ids("before:2026-10-02"), []);
  assert.deepEqual(ids("after:2026-11-23"), ["e", "a"]);
  // after:YYYY means after that year, as before:YYYY means before it.
  assert.deepEqual(ids("after:2025 before:2026-11"), ["c"]);
  assert.deepEqual(ids("after:2026"), []);
});

test("is:untagged and is:filed", () => {
  assert.deepEqual(ids("is:untagged"), ["e", "c"]);
  assert.deepEqual(ids("is:filed"), ["e"]);
  assert.deepEqual(rows.filter(inInbox).map((r) => r.noteId), ["c"]);
});

test("search words rank by relevance, or list by date", () => {
  assert.deepEqual(ids("hose", { order: "relevance" }), ["a"]);
  assert.deepEqual(ids("hose", { trash: true }), ["d"]);
  assert.deepEqual(ids("garden", { order: "oldest" }), ["a"]);
});

test("a recently opened note ranks higher", () => {
  const both = [row("x", "Hose one", "2026-01-01T00:00:00Z"), row("y", "Hose two", "2026-01-01T00:00:00Z")];
  const i = new SearchIndex();
  for (const r of both) i.update({ id: r.noteId, title: r.title, tags: r.tags, text: r.text });
  const opened = new Map([["y", opts.now - 3_600_000]]);
  assert.deepEqual(
    listNotes(both, i, parseQuery("hose"), { ...opts, order: "relevance", opened }).map((l) => l.row.noteId),
    ["y", "x"],
  );
});

test("a snippet skips the title line and starts near the first match", () => {
  assert.equal(snippet("# Title\n\nSome **bold** text #tag", []), "Some bold text #tag");
  const hash = "a".repeat(64);
  assert.equal(snippet(`Title\n![garden sketch](attachments/${hash}.png) and [report.pdf](attachments/${hash}.pdf)`, []), "garden sketch and report.pdf");
  const long = `Title\n${"filler ".repeat(30)}needle here`;
  assert.ok(snippet(long, ["needle"]).startsWith("…"));
  assert.ok(snippet(long, ["needle"]).includes("needle here"));
  assert.equal(snippet("Only a title", []), "");
});
