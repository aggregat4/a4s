import test from "node:test";
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import {
  DEFAULT_INBOX_FOLDER,
  planImport,
  type ImportOptions,
  type ImportedBefore,
  type Vault,
} from "../../../src/domain/obsidian-import.js";

type VaultNote = Vault["notes"][number];
type VaultFile = Vault["otherFiles"][number];

const ZONE = "Europe/Brussels";
const MODIFIED = Date.UTC(2024, 2, 1, 9, 0, 0);

function note(path: string, text: string, sha256 = `hash of ${path}`): VaultNote {
  return { path, text, lastModified: MODIFIED, sha256 };
}

/** A stand-in for the SHA-256 of a file's bytes. */
function sha(path: string): string {
  return createHash("sha256").update(path).digest("hex");
}

function file(path: string, size = 1000, type = /\.png$/.test(path) ? "image/png" : "application/pdf"): VaultFile {
  return { path, size, type, sha256: size > 16 * 1024 * 1024 ? null : sha(path) };
}

function before(n: VaultNote, noteId: string, text = n.text): ImportedBefore {
  return { path: n.path, sha256: n.sha256, noteId, text };
}

function options(extra: Partial<ImportOptions> = {}): ImportOptions {
  return { inboxFolder: DEFAULT_INBOX_FOLDER, excludedFolders: new Set(), fields: {}, timeZone: ZONE, ...extra };
}

function plan(notes: VaultNote[], extra: Partial<ImportOptions> = {}, earlier: ImportedBefore[] = [], otherFiles: VaultFile[] = []) {
  const vault: Vault = { notes, otherFiles };
  return planImport(vault, options(extra), earlier);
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
    [file("Attachments/photo.png"), file("img/chart.png")],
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
  const { notes, report } = plan(vault, {}, [before(vault[0], "same"), { ...before(vault[1], "changed"), sha256: "c1" }]);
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

test("embeds are resolved as Obsidian does and become attachment references", () => {
  const files = [
    file("Trips/photo.png"),
    file("Attachments/photo.png"),
    file("Attachments/deep/photo.png"),
    file("Attachments/plan.png"),
    file("Attachments/report.pdf"),
    file("Trips/img/map 1.png"),
  ];
  const planned = plan(
    [
      note(
        "Trips/Rome.md",
        [
          "Rome",
          "![[photo.png]]", // relative to the note
          "![[Attachments/photo.png|300]]", // a path from the top; the size is dropped
          "![[plan.png|The plan]] and ![[deep/photo.png]]", // by name anywhere, or by the end of a path
          "![[report.pdf]]", // a file other than an image becomes a link
          "![Map](img/map%201.png) ![](<img/map 1.png> \"Title\")", // Markdown embeds, relative and encoded
          "![[missing.png]] `![[photo.png]]`", // not in the vault; in code
          "```",
          "![[photo.png]]",
          "```",
        ].join("\n"),
      ),
    ],
    {},
    [],
    files,
  );
  const ref = (path: string, ext = "png") => `attachments/${sha(path)}.${ext}`;
  assert.equal(
    planned.notes[0].text,
    [
      "Rome",
      `![photo](${ref("Trips/photo.png")})`,
      `![photo](${ref("Attachments/photo.png")})`,
      `![The plan](${ref("Attachments/plan.png")}) and ![photo](${ref("Attachments/deep/photo.png")})`,
      `[report.pdf](${ref("Attachments/report.pdf", "pdf")})`,
      `![Map](${ref("Trips/img/map 1.png")}) ![map 1](${ref("Trips/img/map 1.png")})`,
      "![[missing.png]] `![[photo.png]]`",
      "```",
      "![[photo.png]]",
      "```",
      "#trips",
    ].join("\n"),
  );
  assert.deepEqual(
    planned.notes[0].attachments.map((a) => a.path),
    ["Trips/photo.png", "Attachments/photo.png", "Attachments/plan.png", "Attachments/deep/photo.png", "Attachments/report.pdf", "Trips/img/map 1.png"],
  );
  assert.deepEqual(planned.report.unresolvedEmbeds, ["Trips/Rome.md: missing.png"]);
  assert.equal(planned.report.embeds, 8);
  assert.deepEqual(planned.report.attachments, { images: 5, others: 1, bytes: 6000 });
});

test("a file of that name anywhere in the vault is found by its shortest path", () => {
  const planned = plan([note("Notes/A.md", "A\n![[photo.png]]")], {}, [], [file("Z/deeper/photo.png"), file("B/photo.png"), file("A/photo.png")]);
  assert.equal(planned.notes[0].text, `A\n![photo](attachments/${sha("A/photo.png")}.png)\n#notes`);
});

test("embedded notes, files too large and web images stay as text", () => {
  const planned = plan(
    [note("A.md", "A\n![[B]] ![[B#Part]] ![[film.mov]] ![web](https://example.org/x.png)"), note("B.md", "B")],
    {},
    [],
    [file("film.mov", 17 * 1024 * 1024, "video/quicktime")],
  );
  assert.equal(planned.notes[0].text, "A\n![[B]] ![[B#Part]] ![[film.mov]] ![web](https://example.org/x.png)");
  assert.deepEqual(planned.notes[0].attachments, []);
  assert.equal(planned.report.embeddedNotes, 2);
  assert.deepEqual(planned.report.tooLargeEmbeds, ["A.md: film.mov"]);
  assert.deepEqual(planned.report.unresolvedEmbeds, []);
  assert.deepEqual(planned.report.attachments, { images: 0, others: 0, bytes: 0 });
});

test("a file embedded by several notes is one attachment in the report", () => {
  const { notes, report } = plan([note("A.md", "A\n![[p.png]]"), note("B.md", "B\n![[p.png]] ![[p.png]]")], {}, [], [file("p.png", 2048)]);
  assert.deepEqual(
    notes.map((n) => n.attachments.length),
    [1, 1],
  );
  assert.deepEqual(report.attachments, { images: 1, others: 0, bytes: 2048 });
});

test("a rerun converts the embeds of unchanged notes imported before attachments existed", () => {
  const same = note("Same.md", "Same\n![[p.png]]", "s1");
  const done = note("Done.md", "Done\n![[p.png]]", "d1");
  const changed = note("Changed.md", "Changed\n![[p.png]]", "c2");
  const { notes, conversions, report } = plan(
    [same, done, changed],
    {},
    [
      // Edited in Notes since; its embed is still text.
      before(same, "same-id", "Same, edited\n![[p.png]]"),
      before(done, "done-id", `Done\n![p](attachments/${sha("p.png")}.png)`),
      { ...before(changed, "changed-id"), sha256: "c1" },
    ],
    [file("p.png")],
  );
  assert.deepEqual(notes, []);
  assert.deepEqual(
    conversions.map((c) => [c.noteId, c.path, c.attachments.map((a) => a.path)]),
    [["same-id", "Same.md", ["p.png"]]],
  );
  assert.equal(report.alreadyImported, 2);
  assert.deepEqual(report.changedSinceImport, ["Changed.md"]);
  assert.deepEqual(report.attachments, { images: 1, others: 0, bytes: 1000 });
});

test("a Notes export imports again as it was, with its attachments", () => {
  const image = sha("rose bytes");
  const pdf = sha("plan bytes");
  const files: VaultFile[] = [
    { path: `attachments/${image}.png`, size: 10, type: "image/png", sha256: image },
    { path: `attachments/${pdf}.pdf`, size: 20, type: "application/pdf", sha256: pdf },
    // A file changed since it was exported is stored under its new hash.
    { path: `attachments/${sha("old")}.png`, size: 30, type: "image/png", sha256: sha("new") },
  ];
  const text = `Garden\n![rose](attachments/${image}.png)\n[plan.pdf](attachments/${pdf}.pdf)\n![old](attachments/${sha("old")}.png)`;
  const planned = plan([note("Garden.md", text)], {}, [], files);
  assert.equal(
    planned.notes[0].text,
    `Garden\n![rose](attachments/${image}.png)\n[plan.pdf](attachments/${pdf}.pdf)\n![old](attachments/${sha("new")}.png)`,
  );
  assert.deepEqual(
    planned.notes[0].attachments.map((a) => a.sha256),
    [image, pdf, sha("new")],
  );
  assert.deepEqual(planned.report.attachments, { images: 2, others: 1, bytes: 60 });
  // One whose file is not in the vault is listed.
  const lost = plan([note("Lost.md", `Lost\n[plan.pdf](attachments/${pdf}.pdf)`)]);
  assert.deepEqual(lost.report.unresolvedEmbeds, [`Lost.md: attachments/${pdf}.pdf`]);
});
