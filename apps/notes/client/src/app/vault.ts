/**
 * Reads an Obsidian vault the user picked, and imports the planned notes
 * with the files they embed (notes-spec §10). The plan itself is
 * domain/obsidian-import.ts.
 */

import type { Metadata } from "../crdt/registry.js";
import { MAX_ATTACHMENT_BYTES, sha256Hex } from "../domain/attachments.js";
import { changing, embedResolver, noteEmbeds, type EmbeddedFile } from "../domain/obsidian-embeds.js";
import type { ImportedBefore, ImportPlan, Vault } from "../domain/obsidian-import.js";
import type { NoteRow } from "../storage/note-store.js";
import type { Session } from "./session.js";

/** A file from a folder picker, with its path inside the picked folder. */
type PickedFile = { file: File; path: string };

/** A vault as read, with its files to read embedded ones from. */
export type ReadVault = { vault: Vault; files: ReadonlyMap<string, File> };

/**
 * The files of a folder picked with `<input type="file" webkitdirectory>`.
 * Their paths start with the picked folder's name, which is dropped.
 */
export function pickedFiles(files: Iterable<File>): PickedFile[] {
  return [...files].map((file) => ({ file, path: (file.webkitRelativePath || file.name).split("/").slice(1).join("/") || file.name }));
}

/**
 * Reads the vault's Markdown files, and hashes its other files so embeds
 * can refer to them. Hidden folders are skipped.
 */
export async function readVault(picked: PickedFile[]): Promise<ReadVault> {
  const vault: Vault = { notes: [], otherFiles: [] };
  const files = new Map<string, File>();
  const decoder = new TextDecoder();
  for (const { file, path } of picked) {
    if (path.split("/").some((part) => part.startsWith("."))) continue;
    files.set(path, file);
    if (!/\.md$/i.test(path)) {
      // A file too large to be an attachment is not read.
      const sha256 = file.size > MAX_ATTACHMENT_BYTES ? null : await sha256Hex(await file.arrayBuffer());
      vault.otherFiles.push({ path, size: file.size, type: file.type || "application/octet-stream", sha256 });
      continue;
    }
    const bytes = await file.arrayBuffer();
    vault.notes.push({ path, text: decoder.decode(bytes), lastModified: file.lastModified, sha256: await sha256Hex(bytes) });
  }
  return { vault, files };
}

/** The notes earlier imports made, so a rerun skips or converts them. */
export function importedBefore(rows: Iterable<NoteRow>): ImportedBefore[] {
  const out: ImportedBefore[] = [];
  for (const r of rows) if (r.metadata?.importedFrom) out.push({ ...r.metadata.importedFrom, noteId: r.noteId, text: r.text });
  return out;
}

/**
 * Reads embedded files again for saving. A file that changed since the
 * vault was read would no longer match the references, so the import stops.
 */
async function readAttachments(read: ReadVault, embedded: readonly EmbeddedFile[]): Promise<Map<string, { hash: string; type: string; bytes: ArrayBuffer }>> {
  const out = new Map<string, { hash: string; type: string; bytes: ArrayBuffer }>();
  for (const f of embedded) {
    const file = read.files.get(f.path);
    const bytes = file ? await file.arrayBuffer() : null;
    if (!bytes || (await sha256Hex(bytes)) !== f.sha256) throw new Error(`${f.path} changed since the vault was read. Choose the folder again.`);
    out.set(f.sha256, { hash: f.sha256, type: f.type, bytes });
  }
  return out;
}

/**
 * Creates the planned notes one by one, each in a transaction of its own
 * with its importedFrom and the files it embeds, so an import that stops
 * halfway is simply run again. Then converts the embeds of notes imported
 * before, by an ordinary edit each. Stops before the next note once
 * `stopped` returns true. Returns how many notes it created or converted.
 */
export async function importNotes(
  session: Session,
  read: ReadVault,
  plan: ImportPlan,
  options: { device: string; timeZone: string; stopped: () => boolean; progress: (done: number) => void },
): Promise<number> {
  let done = 0;
  for (const n of plan.notes) {
    if (options.stopped()) return done;
    const metadata: Metadata = {
      createdAt: n.createdAt,
      timeZone: options.timeZone,
      device: options.device,
      source: "import",
      context: "import",
      importedFrom: { path: n.path, sha256: n.sha256 },
    };
    const attachments = await readAttachments(read, n.attachments);
    await session.createNote(metadata, n.text, [...attachments.values()]);
    options.progress(++done);
  }
  const resolve = embedResolver(
    read.vault.notes.map((n) => n.path),
    read.vault.otherFiles,
  );
  for (const c of plan.conversions) {
    if (options.stopped()) return done;
    const files = await readAttachments(read, c.attachments);
    // The edits are made on the note's text as saved, which may differ from
    // the report's; only files read above are embedded.
    await session.editNote(c.noteId, (text) => {
      const conversions = changing(text, noteEmbeds(text, c.path, resolve).conversions).filter((e) => files.has(e.file.sha256));
      return { edits: conversions, attachments: [...new Set(conversions.map((e) => files.get(e.file.sha256)!))] };
    });
    options.progress(++done);
  }
  return done;
}
