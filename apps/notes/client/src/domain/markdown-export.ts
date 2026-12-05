/**
 * The Markdown export (notes-spec §10): one file per note, with YAML front
 * matter, so the export opens in Obsidian or any Markdown tool. Pure logic.
 */

import type { NoteRow } from "../storage/note-store.js";

export type ExportedFile = { path: string; text: string };

/** An attachment to write beside the notes, at the path they refer to it by. */
type ExportedAttachment = { path: string; hash: string };

/** An attachment a note refers to that the exporter does not have. */
export type MissingAttachment = { note: string; path: string };

/** A reference as notes write it: `](attachments/<sha256>.<ext>)`. */
const REFERENCE = /\]\((attachments\/([0-9a-f]{64})(?:\.[a-z0-9]{1,10})?)\)/g;

/** Notes in Trash go in this folder, which Obsidian also uses and hides. */
const TRASH_FOLDER = ".trash";
const MAX_NAME_LENGTH = 100;

/** Every note as a Markdown file, oldest first, each with a unique name. */
export function exportNotes(rows: readonly NoteRow[]): ExportedFile[] {
  const notes = rows
    .filter((r) => r.metadata !== null)
    .slice()
    .sort((a, b) => Date.parse(a.metadata!.createdAt) - Date.parse(b.metadata!.createdAt) || (a.noteId < b.noteId ? -1 : 1));
  // Names are compared without case: most file systems ignore it.
  const taken = new Set<string>();
  return notes.map((row) => {
    const folder = row.trashed ? `${TRASH_FOLDER}/` : "";
    const base = fileName(row.title);
    let path = `${folder}${base}.md`;
    for (let n = 2; taken.has(path.toLowerCase()); n++) path = `${folder}${base} ${n}.md`;
    taken.add(path.toLowerCase());
    return { path, text: frontMatter(row) + row.text + (row.text.endsWith("\n") ? "" : "\n") };
  });
}

/** A note's title as a file name that every common file system accepts. */
function fileName(title: string): string {
  const cleaned = title
    // Characters Windows, macOS or Obsidian links do not allow in names.
    .replace(/[\\/:*?"<>|#^[\]\p{Cc}]/gu, " ")
    .replace(/\s+/g, " ")
    .trim()
    // A leading dot hides a file; a trailing one is dropped by Windows.
    .replace(/^\.+|\.+$/g, "")
    .trim();
  const short = Array.from(cleaned).slice(0, MAX_NAME_LENGTH).join("").trim();
  return short === "" ? "Untitled" : short;
}

function frontMatter(row: NoteRow): string {
  const meta = row.metadata!;
  const lines = ["---", `created: ${meta.createdAt}`];
  if (row.noteDate !== null) lines.push(`date: ${row.noteDate}`);
  lines.push(`timeZone: ${yamlString(meta.timeZone)}`, `device: ${yamlString(meta.device)}`);
  if (row.tags.length > 0) lines.push("tags:", ...row.tags.map((t) => `  - ${yamlString(t)}`));
  lines.push("---", "");
  return lines.join("\n");
}

const PLAIN = /^[\p{L}][\p{L}\p{M}\p{N}_\-/ ]*$/u;
const RESERVED = /^(true|false|yes|no|on|off|null|y|n)$/i;

/** A YAML string: plain when that cannot be read as anything else, else quoted. */
function yamlString(s: string): string {
  return PLAIN.test(s) && !RESERVED.test(s) && s.trim() === s ? s : JSON.stringify(s);
}

/**
 * The attachments exported notes refer to, each once at the path the notes
 * use, so their links open (notes-spec §10). Those the exporter does not
 * have are listed instead, once per note and path.
 */
export function exportAttachments(
  files: readonly ExportedFile[],
  has: (hash: string) => boolean,
): { attachments: ExportedAttachment[]; missing: MissingAttachment[] } {
  const attachments = new Map<string, ExportedAttachment>();
  const missing: MissingAttachment[] = [];
  for (const file of files) {
    const missed = new Set<string>();
    for (const [, path, hash] of file.text.matchAll(REFERENCE)) {
      if (has(hash)) {
        if (!attachments.has(path)) attachments.set(path, { path, hash });
      } else if (!missed.has(path)) {
        missed.add(path);
        missing.push({ note: file.path, path });
      }
    }
  }
  return { attachments: [...attachments.values()], missing };
}

/** The distinct hashes of the attachments some exported notes refer to. */
export function referencedHashes(files: readonly ExportedFile[]): string[] {
  return [...new Set(files.flatMap((f) => Array.from(f.text.matchAll(REFERENCE), (m) => m[2])))];
}
