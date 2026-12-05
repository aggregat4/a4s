/**
 * The client export (notes-spec §10): every note as Markdown, and the
 * attachments they refer to, in one zip.
 */

import { exportAttachments, exportNotes, referencedHashes, type MissingAttachment } from "../domain/markdown-export.js";
import { localTimestamp } from "../shared/time.js";
import { zip, type ZipEntry } from "../shared/zip.js";
import type { NoteRow } from "../storage/note-store.js";

/**
 * Makes the export. `attachment` gives an attachment's bytes, from this
 * device or the server; those neither has are listed as missing.
 */
export async function exportArchive(
  rows: readonly NoteRow[],
  now: Date,
  attachment: (hash: string) => Promise<ArrayBuffer | undefined>,
): Promise<{ fileName: string; blob: Blob; missing: MissingAttachment[] }> {
  const encoder = new TextEncoder();
  const notes = exportNotes(rows);
  const bytes = new Map<string, Uint8Array>();
  for (const hash of referencedHashes(notes)) {
    const data = await attachment(hash);
    if (data) bytes.set(hash, new Uint8Array(data));
  }
  const { attachments, missing } = exportAttachments(notes, (hash) => bytes.has(hash));
  const files: ZipEntry[] = [
    ...notes.map((f) => ({ path: f.path, data: encoder.encode(f.text) })),
    ...attachments.map((a) => ({ path: a.path, data: bytes.get(a.hash)! })),
  ];
  return {
    fileName: `notes-${localTimestamp(now).slice(0, 10)}.zip`,
    blob: new Blob([zip(files, now)], { type: "application/zip" }),
    missing,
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
