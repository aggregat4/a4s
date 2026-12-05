/**
 * Reads an Obsidian vault the user picked, and imports the planned notes
 * (notes-spec §10). The plan itself is domain/obsidian-import.ts.
 */

import type { Metadata } from "../crdt/registry.js";
import type { ImportedBefore, PlannedNote, Vault } from "../domain/obsidian-import.js";
import type { NoteRow } from "../storage/note-store.js";
import type { Session } from "./session.js";

/** A file from a folder picker, with its path inside the picked folder. */
type PickedFile = { file: File; path: string };

/**
 * The files of a folder picked with `<input type="file" webkitdirectory>`.
 * Their paths start with the picked folder's name, which is dropped.
 */
export function pickedFiles(files: Iterable<File>): PickedFile[] {
  return [...files].map((file) => ({ file, path: (file.webkitRelativePath || file.name).split("/").slice(1).join("/") || file.name }));
}

async function sha256(bytes: ArrayBuffer): Promise<string> {
  const digest = new Uint8Array(await crypto.subtle.digest("SHA-256", bytes));
  return Array.from(digest, (b) => b.toString(16).padStart(2, "0")).join("");
}

/** Reads the vault's Markdown files; other files are only listed. Hidden folders are skipped. */
export async function readVault(files: PickedFile[]): Promise<Vault> {
  const vault: Vault = { notes: [], otherFiles: [] };
  const decoder = new TextDecoder();
  for (const { file, path } of files) {
    if (path.split("/").some((part) => part.startsWith("."))) continue;
    if (!/\.md$/i.test(path)) {
      vault.otherFiles.push(path);
      continue;
    }
    const bytes = await file.arrayBuffer();
    vault.notes.push({ path, text: decoder.decode(bytes), lastModified: file.lastModified, sha256: await sha256(bytes) });
  }
  return vault;
}

/** Where earlier imports came from, so a rerun skips them. */
export function importedBefore(rows: Iterable<NoteRow>): ImportedBefore[] {
  const out: ImportedBefore[] = [];
  for (const r of rows) if (r.metadata?.importedFrom) out.push(r.metadata.importedFrom);
  return out;
}

/**
 * Creates the planned notes one by one, each in a transaction of its own
 * with its importedFrom, so an import that stops halfway is simply run
 * again. Stops before the next note once `stopped` returns true.
 */
export async function importNotes(
  session: Session,
  notes: readonly PlannedNote[],
  options: { device: string; timeZone: string; stopped: () => boolean; progress: (done: number) => void },
): Promise<number> {
  let done = 0;
  for (const n of notes) {
    if (options.stopped()) break;
    const metadata: Metadata = {
      createdAt: n.createdAt,
      timeZone: options.timeZone,
      device: options.device,
      source: "import",
      context: "import",
      importedFrom: { path: n.path, sha256: n.sha256 },
    };
    await session.createNote(metadata, n.text);
    options.progress(++done);
  }
  return done;
}
