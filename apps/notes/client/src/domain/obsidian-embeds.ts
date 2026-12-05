/**
 * Embeds in Obsidian notes (notes-spec §10): `![[photo.png]]`,
 * `![[photo.png|300]]` and `![alt](path/photo.png)`, resolved to the files
 * of the vault as Obsidian does and rewritten as attachment references
 * (§11). Pure logic: reading and hashing the files happen elsewhere.
 */

import { attachmentReference, isAttachmentTarget, MAX_ATTACHMENT_BYTES } from "./attachments.js";
import { proseLines } from "./derive.js";
import type { TextEdit } from "./tag-edits.js";

/** A file of the vault that is not a note. */
export type VaultFile = {
  /** The path in the vault, with "/" between folders. */
  path: string;
  size: number;
  /** Its media type, as the browser gives it. */
  type: string;
  /** Hex SHA-256 of its bytes, or null when it is too large to be an attachment. */
  sha256: string | null;
};

/** A file a note embeds, which is saved as an attachment with the note. */
export type EmbeddedFile = { path: string; sha256: string; type: string; size: number };

/** One embed of a note that becomes an attachment reference. */
type Conversion = TextEdit & { file: EmbeddedFile };

export type NoteEmbeds = {
  /** Embeds of files, with the edit that makes each an attachment reference. */
  conversions: Conversion[];
  /** Embeds of other notes, which stay as text. */
  notes: number;
  /** Embeds whose file is not in the vault, as written. */
  unresolved: string[];
  /** Embeds of files too large to be attachments, by path. */
  tooLarge: string[];
};

type Target = { kind: "note"; path: string } | { kind: "file"; file: VaultFile };

/** Finds what an embed refers to, as Obsidian does. */
export type EmbedResolver = (target: string, from: string) => Target | null;

/** Folders and files starting with a dot (.obsidian, .trash) are never imported. */
export function hidden(path: string): boolean {
  return path.split("/").some((part) => part.startsWith("."));
}

export function folderOf(path: string): string {
  const i = path.lastIndexOf("/");
  return i < 0 ? "" : path.slice(0, i);
}

export function baseName(path: string): string {
  return path.slice(path.lastIndexOf("/") + 1);
}

/**
 * Resolves embeds against the vault's notes and files: a path relative to
 * the embedding note, else a path from the vault's top, else a file of that
 * name (or ending in that path) anywhere in the vault, the shortest path
 * first. Names are compared ignoring case, and a target without an
 * extension names a note.
 */
export function embedResolver(notePaths: readonly string[], files: readonly VaultFile[]): EmbedResolver {
  const targets: { path: string; target: Target }[] = [
    ...notePaths.map((path) => ({ path, target: { kind: "note" as const, path } })),
    ...files.map((file) => ({ path: file.path, target: { kind: "file" as const, file } })),
  ].filter((t) => !hidden(t.path));
  targets.sort((a, b) => a.path.length - b.path.length || (a.path < b.path ? -1 : a.path > b.path ? 1 : 0));
  const byPath = new Map<string, Target>();
  const byName = new Map<string, { path: string; target: Target }[]>();
  for (const t of targets) {
    const key = t.path.toLowerCase();
    if (!byPath.has(key)) byPath.set(key, t.target);
    const name = baseName(key);
    if (!byName.has(name)) byName.set(name, []);
    byName.get(name)!.push({ path: key, target: t.target });
  }
  const find = (target: string, from: string): Target | null => {
    const folder = folderOf(from).toLowerCase();
    const relative = byPath.get(normalizePath(folder === "" ? target : `${folder}/${target}`));
    if (relative) return relative;
    const path = normalizePath(target);
    const absolute = byPath.get(path);
    if (absolute) return absolute;
    const named = byName.get(baseName(path))?.find((t) => t.path === path || t.path.endsWith(`/${path}`));
    return named?.target ?? null;
  };
  return (target, from) => {
    const t = target.toLowerCase();
    return find(t, from) ?? (/\.[^./]+$/.test(t) ? null : find(`${t}.md`, from));
  };
}

const WIKI_EMBED = /!\[\[([^\]\n]+)\]\]/g;
const MARKDOWN_EMBED = /!\[([^\]\n]*)\]\(([^)\n]+)\)/g;
/** A link to an attachment, as a Notes export writes one for a file other than an image. */
const ATTACHMENT_LINK = /(?<!!)\[([^\]\n]*)\]\((attachments\/[0-9a-f]{64}(?:\.[a-z0-9]{1,10})?)\)/g;

/** An Obsidian size, as in `|300` or `|300x200`, which the rewrite drops. */
const SIZE = /^\d+(?:x\d+)?$/;

type Found = { from: number; to: number; written: string; target: string; label: string | undefined };

/** The embeds of a text outside code, with their code point ranges. */
function findEmbeds(text: string): Found[] {
  const out: Found[] = [];
  let offset = 0;
  for (const { line, prose } of proseLines(text.split("\n"))) {
    if (prose !== null) {
      const at = (index: number, written: string) => {
        const from = offset + Array.from(prose.slice(0, index)).length;
        return { from, to: from + Array.from(written).length, written };
      };
      for (const m of prose.matchAll(WIKI_EMBED)) {
        // In a table the "|" is escaped, which leaves a "\" on the target.
        const [target, ...alias] = m[1].split("|");
        const label = alias.join("|").trim();
        out.push({ ...at(m.index, m[0]), target: target.split("#")[0].replace(/\\$/, "").trim(), label: label === "" || SIZE.test(label) ? undefined : label });
      }
      for (const m of prose.matchAll(MARKDOWN_EMBED)) {
        // A target in angle brackets may hold spaces; either may have a title after it.
        const written = m[2].trim();
        const target = written.startsWith("<") ? (/^<([^>]*)>/.exec(written)?.[1] ?? written.slice(1)) : written.split(/\s+["']/)[0];
        // Web addresses stay as they are.
        if (/^[a-z][a-z0-9+.-]*:/i.test(target)) continue;
        const label = m[1].replace(/\|\s*\d+(?:x\d+)?\s*$/, "").trim();
        out.push({ ...at(m.index, m[0]), target: decodeTarget(target), label: label === "" ? undefined : label });
      }
      for (const m of prose.matchAll(ATTACHMENT_LINK)) {
        out.push({ ...at(m.index, m[0]), target: m[2], label: m[1].trim() === "" ? undefined : m[1].trim() });
      }
    }
    offset += Array.from(line).length + 1;
  }
  return out.sort((a, b) => a.from - b.from);
}

/** The embeds of a note's text at `path`, and how each is converted. */
export function noteEmbeds(text: string, path: string, resolve: EmbedResolver): NoteEmbeds {
  const result: NoteEmbeds = { conversions: [], notes: 0, unresolved: [], tooLarge: [] };
  for (const e of findEmbeds(text)) {
    const target = resolve(e.target, path);
    if (!target) {
      result.unresolved.push(e.target);
    } else if (target.kind === "note") {
      result.notes++;
    } else if (target.file.sha256 === null || target.file.size > MAX_ATTACHMENT_BYTES) {
      result.tooLarge.push(target.file.path);
    } else {
      const { path: filePath, sha256, type, size } = target.file;
      // A reference to these very bytes, as in a Notes export, stays as written.
      const same = isAttachmentTarget(e.target) && e.target.startsWith(`attachments/${sha256}`);
      const insert = same ? e.written : attachmentReference(sha256, type, baseName(filePath), e.label);
      result.conversions.push({ from: e.from, to: e.to, insert, file: { path: filePath, sha256, type, size } });
    }
  }
  return result;
}

/** The conversions that change the text: those whose reference differs from what is written. */
export function changing<T extends TextEdit>(text: string, conversions: readonly T[]): T[] {
  const chars = Array.from(text);
  return conversions.filter((c) => chars.slice(c.from, c.to).join("") !== c.insert);
}

/** Applies non-overlapping edits, in code points, to a text. */
export function applyEdits(text: string, edits: readonly TextEdit[]): string {
  const chars = Array.from(text);
  for (const e of [...edits].sort((a, b) => b.from - a.from)) chars.splice(e.from, e.to - e.from, e.insert);
  return chars.join("");
}

/** The distinct files of some conversions, in order. */
export function embeddedFiles(conversions: readonly Conversion[]): EmbeddedFile[] {
  const seen = new Map<string, EmbeddedFile>();
  for (const c of conversions) if (!seen.has(c.file.sha256)) seen.set(c.file.sha256, c.file);
  return [...seen.values()];
}

function decodeTarget(target: string): string {
  try {
    return decodeURIComponent(target);
  } catch {
    return target;
  }
}

/** Resolves `.` and `..` in a path inside the vault. */
function normalizePath(path: string): string {
  const out: string[] = [];
  for (const part of path.split("/")) {
    if (part === "..") out.pop();
    else if (part !== "." && part !== "") out.push(part);
  }
  return out.join("/");
}
