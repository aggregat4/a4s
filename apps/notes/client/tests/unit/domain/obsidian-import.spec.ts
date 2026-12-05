import test from "node:test";
import assert from "node:assert/strict";
import {
  DEFAULT_INBOX_FOLDER,
  planImport,
  type ImportOptions,
  type ImportedBefore,
  type Vault,
} from "../../../src/domain/obsidian-import.js";

type VaultNote = Vault["notes"][number];

const ZONE = "Europe/Brussels";
const MODIFIED = Date.UTC(2024, 2, 1, 9, 0, 0);

function note(path: string, text: string, sha256 = `hash of ${path}`): VaultNote {
  return { path, text, lastModified: MODIFIED, sha256 };
}

function options(extra: Partial<ImportOptions> = {}): ImportOptions {
  return { inboxFolder: DEFAULT_INBOX_FOLDER, excludedFolders: new Set(), fields: {}, timeZone: ZONE, ...extra };
}

function plan(notes: VaultNote[], extra: Partial<ImportOptions> = {}, before: ImportedBefore[] = [], otherFiles: string[] = []) {
  const vault: Vault = { notes, otherFiles };
  return planImport(vault, options(extra), before);
}

function only(notes: VaultNote[], extra: Partial<ImportOptions> = {}) {
  const { notes: planned } = plan(notes, extra);
  assert.equal(planned.length, 1);
  return planned[0];
}

test("the file name becomes the first line unless the body starts with it", () => {
  assert.equal(only([note("Shopping list.md", "milk\neggs")]).text, "Shopping list\n\nmilk\neggs");
  assert.equal(only([note("Shopping list.md", "# Shopping List!\nmilk")]).text, "# Shopping List!\nmilk");
  assert.equal(only([note("Shopping list.md", "")]).text, "Shopping list");
});

test("the folder becomes a tag line at the end; the inbox folder and the top get none", () => {
  assert.equal(only([note("Sysadmin/Hetzner Servers/Backups.md", "Backups\nrestic")]).text, "Backups\nrestic\n#sysadmin/hetzner-servers");
  assert.equal(only([note("Recipes/Soup.md", "Soup\n#vegan")]).text, "Soup\n#vegan #recipes");
  assert.equal(only([note("Recipes/Soup.md", "Soup\n#recipes")]).text, "Soup\n#recipes");
  assert.equal(only([note("_INBOX/Idea.md", "Idea")]).text, "Idea");
  assert.equal(only([note("_INBOX/Later/Idea.md", "Idea")]).text, "Idea");
  assert.equal(only([note("Idea.md", "Idea")]).text, "Idea");
  assert.equal(only([note("Later/Idea.md", "Idea")], { inboxFolder: "Later" }).text, "Idea");
});

test("a folder whose name cannot be a tag sends its notes to the Inbox, and the report says so", () => {
  const { notes, report } = plan([note("2021/Trip.md", "Trip")]);
  assert.equal(notes[0].text, "Trip");
  assert.deepEqual(
    report.folders.map((f) => [f.folder, f.tag, f.invalidTag, f.inbox]),
    [
      ["", null, false, true],
      ["2021", null, true, false],
    ],
  );
});

test("the creation date comes from front matter, then the file name, then the file's time", () => {
  const at = (text: string, path = "Note.md") => only([note(path, text)]);
  assert.deepEqual(
    [at("---\ndate: 20210510T173233_edited\n---\nNote").createdAt, at("---\ndate: 20210510T173233\n---\nNote").dateSource],
    ["2021-05-10T17:32:33+02:00", "frontMatter"],
  );
  assert.equal(at("---\ndate: 2021-05-10T17:32:33Z\n---\nNote").createdAt, "2021-05-10T19:32:33+02:00");
  assert.equal(at("---\ndate: 2021-05-10T17:32:33-04:00\n---\nNote").createdAt, "2021-05-10T23:32:33+02:00");
  assert.equal(at("---\ncreated: 2021-12-10 08:15\n---\nNote").createdAt, "2021-12-10T08:15:00+01:00");
  assert.equal(at("---\ndate: 2021-12-10\n---\nNote").createdAt, "2021-12-10T12:00:00+01:00");
  assert.deepEqual([at("Note", "2021-12-10 Note.md").createdAt, at("Note", "2021-12-10 Note.md").dateSource], ["2021-12-10T12:00:00+01:00", "fileName"]);
  assert.equal(at("Note", "20211210 Note.md").createdAt, "2021-12-10T12:00:00+01:00");
  // Not a date: a 13th month, or more digits.
  assert.equal(at("Note", "2021-13-10 Note.md").dateSource, "fileTime");
  assert.equal(at("Note", "202112100 Note.md").dateSource, "fileTime");
  assert.deepEqual([at("---\ndate: soon\n---\nNote").createdAt, at("---\ndate: soon\n---\nNote").dateSource], ["2024-03-01T10:00:00+01:00", "fileTime"]);
});

test("front-matter fields are used, kept as text or dropped as chosen", () => {
  const text = "---\ntitle: Real title\ntags: [Garden, '#house/plants']\nauthor: Ann\naliases:\n  - one\n  - two\nrating: 5\n---\nBody";
  assert.equal(only([note("x.md", text)]).text, "Real title\n\nBody\n#garden #house/plants");
  assert.equal(
    only([note("x.md", text)], { fields: { author: "text", aliases: "text", tags: "drop", title: "drop" } }).text,
    "x\nauthor: Ann\naliases: one, two\n\nBody",
  );
  // Kept lines go below the body's first line when it is already the title.
  assert.equal(only([note("Body.md", text)], { fields: { title: "drop", tags: "drop", rating: "text" } }).text, "Body\nrating: 5");
});

test("lines in front matter that are not fields are kept as text, and odd fields too", () => {
  const planned = plan([note("Physics.md", "---\nPhysics:\nhttps://example.org/paper\nnot a field\n---\nNotes")]);
  // A field that looks odd is kept as text unless chosen otherwise.
  assert.equal(planned.notes[0].text, "Physics\nPhysics:\nhttps://example.org/paper\nnot a field\n\nNotes");
  assert.equal(planned.report.otherFrontMatterLines, 2);
  assert.deepEqual(
    planned.report.fields.map((f) => [f.key, f.suspicious, f.choice]),
    [["Physics", "has no value", "text"]],
  );
});

test("a file without a closing front-matter line is all body", () => {
  assert.equal(only([note("Rule.md", "---\nRule\ntext")]).text, "Rule\n\n---\nRule\ntext");
});

test("the report counts fields, tags, dates, links, embeds and odd notes", () => {
  const big = "Big\n" + "x".repeat(256 * 1024);
  const { report } = plan(
    [
      note("A.md", "---\ndate: 2021-05-10\nmood: good\n---\nA #todo [[B]] and [[C|see C]]\n![[photo.png]] ![[missing.png]]"),
      note("B.md", "---\nmood: fine\n---\nB #todo #fff #F0C674 ![chart](img/chart.png) ![web](https://example.org/x.png)"),
      note("C.md", "---\nmood: good\n---\n"),
      note("Big.md", big),
    ],
    {},
    [],
    ["Attachments/photo.png", "img/chart.png"],
  );
  assert.deepEqual(
    report.fields.map((f) => [f.key, f.choice, f.notes, f.examples]),
    [
      ["mood", "drop", 3, ["good", "fine"]],
      ["date", "createdAt", 1, ["2021-05-10"]],
    ],
  );
  assert.deepEqual(report.tags, [
    { tag: "todo", notes: 2 },
    { tag: "fff", notes: 1 },
  ]);
  assert.deepEqual(report.dates, { frontMatter: 1, fileName: 0, fileTime: 3 });
  assert.deepEqual([report.wikilinks, report.notesWithWikilinks], [2, 1]);
  assert.equal(report.embeds, 3);
  assert.deepEqual(report.unresolvedEmbeds, ["A.md: missing.png"]);
  assert.deepEqual(report.emptyNotes, ["C.md"]);
  assert.deepEqual(report.largeNotes, ["Big.md"]);
});

test("hidden and excluded folders are left out", () => {
  const { notes, report } = plan(
    [note(".obsidian/x.md", "x"), note(".trash/y.md", "y"), note("Private/Medical/z.md", "z"), note("Private/w.md", "w"), note("Keep/v.md", "v")],
    { excludedFolders: new Set(["Private"]) },
  );
  assert.deepEqual(
    notes.map((n) => n.path),
    ["Keep/v.md"],
  );
  assert.deepEqual(
    report.folders.map((f) => [f.folder, f.files, f.excluded]),
    [
      ["", 0, false],
      ["Keep", 1, false],
      ["Private", 1, true],
      ["Private/Medical", 1, true],
    ],
  );
});

test("a rerun skips notes imported before, and lists those changed since", () => {
  const vault = [note("Same.md", "Same", "s1"), note("Changed.md", "Changed now", "c2"), note("New.md", "New", "n1")];
  const { notes, report } = plan(vault, {}, [
    { path: "Same.md", sha256: "s1" },
    { path: "Changed.md", sha256: "c1" },
  ]);
  assert.deepEqual(
    notes.map((n) => [n.path, n.sha256]),
    [["New.md", "n1"]],
  );
  assert.equal(report.alreadyImported, 1);
  assert.deepEqual(report.changedSinceImport, ["Changed.md"]);
});

test("line endings and a byte order mark are normalized", () => {
  assert.equal(only([note("Note.md", "﻿---\r\nmood: ok\r\n---\r\nNote\r\nline\r\n")]).text, "Note\nline");
});
