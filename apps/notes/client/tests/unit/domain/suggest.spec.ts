import test from "node:test";
import assert from "node:assert/strict";
import { suggestTags } from "../../../src/domain/suggest.js";
import { SearchIndex } from "../../../src/domain/search.js";
import { derive, DERIVATION_VERSION } from "../../../src/domain/derive.js";
import type { NoteRow } from "../../../src/storage/note-store.js";

function row(noteId: string, text: string, extra: Partial<NoteRow> = {}): NoteRow {
  const createdAt = "2026-11-24T08:12:00+01:00";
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

function suggest(rows: NoteRow[], noteId: string, limit?: number): string[] {
  const index = new SearchIndex();
  const byId = new Map(rows.map((r) => [r.noteId, r]));
  for (const r of rows) index.update({ id: r.noteId, title: r.title, tags: r.tags, text: r.text });
  return suggestTags(index, (id) => byId.get(id), byId.get(noteId)!, limit);
}

const notes = [
  row("a", "Hetzner server upgrade\nReboot the server after the kernel update. #sysadmin/hetzner"),
  row("b", "Server backups\nThe backup server keeps a week. #sysadmin"),
  row("c", "Tomatoes\nWater the tomatoes in the garden. #house/garden"),
  row("d", "Garden hose\nThe hose in the garden leaks. #house/garden #errands"),
  row("e", "Old server notes\nA server in Trash. #archive", { trashed: true }),
  row("f", "Weather\nIt rained all week."),
];

test("the tags of the notes most like the one being sorted come first", () => {
  assert.deepEqual(suggest([...notes, row("new", "Kernel update\nThe server needs a reboot.")], "new"), ["sysadmin/hetzner", "sysadmin"]);
  assert.deepEqual(suggest([...notes, row("new", "Garden\nMulch for the tomatoes.")], "new").slice(0, 1), ["house/garden"]);
});

test("notes in Trash, words every note has and short words suggest nothing", () => {
  assert.ok(!suggest([...notes, row("new", "Server room\nA server.")], "new").includes("archive"));
  assert.deepEqual(suggest([row("x", "the cat #pets"), row("new", "the cat")], "new"), []);
  assert.deepEqual(suggest([...notes, row("new", "an it of")], "new"), []);
});

test("suggestions leave out the note's own tags and stop at the limit", () => {
  const all = [...notes, row("new", "Garden hose and tomatoes #errands")];
  const tags = suggest(all, "new");
  assert.ok(!tags.includes("errands"));
  assert.equal(suggest(all, "new", 1).length, 1);
});
