import test from "node:test";
import assert from "node:assert/strict";
import { derive } from "../../../src/domain/derive.js";
import { exportAttachments, exportNotes, referencedHashes } from "../../../src/domain/markdown-export.js";
import type { NoteRow } from "../../../src/storage/note-store.js";
import { readFixtures } from "../helpers/fixtures.js";

// Runner for the shared fixtures in apps/notes/specs/export-fixtures, which
// the server's export passes too.

type FixtureNote = {
  noteId: string;
  text: string;
  /** null for a note whose creation has not arrived. */
  createdAt: string | null;
  timeZone?: string;
  device?: string;
  noteDate?: string;
  trashed?: boolean;
};

type Fixture = {
  cases: {
    name: string;
    notes: FixtureNote[];
    expected?: { path: string; text: string }[];
    expectedPaths?: string[];
    /** The attachments the exporter has, by hash. */
    available?: string[];
    expectedAttachments?: string[];
    expectedMissing?: { note: string; path: string }[];
  }[];
};

function row(n: FixtureNote): NoteRow {
  return {
    noteId: n.noteId,
    text: n.text,
    ...derive(n.text),
    metadata:
      n.createdAt === null
        ? null
        : { createdAt: n.createdAt, timeZone: n.timeZone ?? "Europe/Brussels", device: n.device ?? "desktop", source: "typed", context: "all" },
    noteDate: n.noteDate ?? null,
    filed: false,
    trashed: n.trashed ?? false,
    modifiedAt: n.createdAt ?? "",
    revision: 1,
    derivationVersion: 1,
  };
}

for (const { file, fixture } of readFixtures<Fixture>("export-fixtures")) {
  for (const c of fixture.cases) {
    test(`export fixture ${file}: ${c.name}`, () => {
      const files = exportNotes(c.notes.map(row));
      if (c.expected !== undefined) assert.deepEqual(files, c.expected);
      if (c.expectedPaths !== undefined) {
        assert.deepEqual(
          files.map((f) => f.path),
          c.expectedPaths,
        );
      }
      if (c.expectedAttachments !== undefined) {
        const available = new Set(c.available ?? []);
        const { attachments, missing } = exportAttachments(files, (hash) => available.has(hash));
        assert.deepEqual(
          attachments.map((a) => a.path),
          c.expectedAttachments,
        );
        assert.ok(attachments.every((a) => a.path.startsWith(`attachments/${a.hash}`)));
        assert.deepEqual(missing, c.expectedMissing ?? []);
        // Every hash referred to is either written or missing.
        const hashes = new Set([...attachments.map((a) => a.hash), ...missing.map((m) => m.path.slice(12, 76))]);
        assert.deepEqual(new Set(referencedHashes(files)), hashes);
      }
    });
  }
}
