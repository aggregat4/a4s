/** The client export (notes-spec §10): every note as Markdown, in one zip. */

import { exportNotes } from "../domain/markdown-export.js";
import { localTimestamp } from "../shared/time.js";
import { zip } from "../shared/zip.js";
import type { NoteRow } from "../storage/note-store.js";

export function exportArchive(rows: readonly NoteRow[], now: Date): { fileName: string; blob: Blob } {
  const encoder = new TextEncoder();
  const files = exportNotes(rows).map((f) => ({ path: f.path, data: encoder.encode(f.text) }));
  return {
    fileName: `notes-${localTimestamp(now).slice(0, 10)}.zip`,
    blob: new Blob([zip(files, now)], { type: "application/zip" }),
  };
}

/** Saves a file through the browser's download. */
export function download(fileName: string, blob: Blob): void {
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = fileName;
  link.click();
  // Revoked later: some browsers start the download after click() returns.
  setTimeout(() => URL.revokeObjectURL(url), 60_000);
}
