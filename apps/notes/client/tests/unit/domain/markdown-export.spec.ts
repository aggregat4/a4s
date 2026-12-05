import test from "node:test";
import assert from "node:assert/strict";
import { derive } from "../../../src/domain/derive.js";
import { exportNotes } from "../../../src/domain/markdown-export.js";
import type { NoteRow } from "../../../src/storage/note-store.js";

let n = 0;
function row(text: string, createdAt: string, extra: Partial<NoteRow> = {}): NoteRow {
  return {
    noteId: `note-${n++}`,
    text,
    ...derive(text),
    metadata: { createdAt, timeZone: "Europe/Brussels", device: "desktop", source: "typed", context: "all" },
    noteDate: null,
    filed: false,
    trashed: false,
    modifiedAt: createdAt,
    revision: 1,
    derivationVersion: 1,
    ...extra,
  };
}

test("each note is a Markdown file with front matter, named after its title", () => {
  const files = exportNotes([row("Garden plans\nRoses #house/garden #todo", "2026-11-25T09:14:03+01:00")]);
  assert.deepEqual(files, [
    {
      path: "Garden plans.md",
      text: [
        "---",
        "created: 2026-11-25T09:14:03+01:00",
        "timeZone: Europe/Brussels",
        "device: desktop",
        "tags:",
        "  - house/garden",
        "  - todo",
        "---",
        "Garden plans",
        "Roses #house/garden #todo",
        "",
      ].join("\n"),
    },
  ]);
});

test("a corrected date is exported, and a device label is quoted when needed", () => {
  const [file] = exportNotes([row("Note", "2026-11-25T09:14:03+01:00", { noteDate: "2020-01-02T10:00:00+01:00", metadata: { createdAt: "2026-11-25T09:14:03+01:00", timeZone: "Europe/Brussels", device: "Kitchen's: phone", source: "typed", context: "all" } })]);
  assert.match(file.text, /\ndate: 2020-01-02T10:00:00\+01:00\n/);
  assert.match(file.text, /\ndevice: "Kitchen's: phone"\n/);
  assert.doesNotMatch(file.text, /tags:/);
});

test("file names are safe and unique, oldest note first, and Trash has a folder", () => {
  const files = exportNotes([
    row("Plan", "2026-11-26T09:00:00+01:00"),
    row("plan", "2026-11-25T09:00:00+01:00"),
    row("a/b: c? #x", "2026-11-27T09:00:00+01:00"),
    row("", "2026-11-28T09:00:00+01:00"),
    row("...hidden.", "2026-11-29T09:00:00+01:00"),
    row("Thrown away", "2026-11-30T09:00:00+01:00", { trashed: true }),
    { ...row("Not created", "2026-11-30T09:00:00+01:00"), metadata: null },
  ]);
  assert.deepEqual(
    files.map((f) => f.path),
    ["plan.md", "Plan 2.md", "a b c x.md", "Untitled.md", "hidden.md", ".trash/Thrown away.md"],
  );
});
