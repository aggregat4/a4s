/**
 * The basic Obsidian import (notes-spec §10): turns the Markdown files of a
 * vault into the notes to create, and the pre-import report that is shown
 * before anything is written. Embedded files become attachments
 * (obsidian-embeds.ts). Pure logic: reading the files, hashing them and
 * saving the notes happen elsewhere.
 */

import { isImage } from "./attachments.js";
import { zonedInstant, zonedTimestamp } from "../shared/time.js";
import { derive, tagOccurrences } from "./derive.js";
import { applyEdits, baseName, changing, embeddedFiles, embedResolver, folderOf, hidden, noteEmbeds, type EmbeddedFile, type VaultFile } from "./obsidian-embeds.js";
import { addTagEdit, cleanTag, type TextEdit } from "./tag-edits.js";

/** A Markdown file of the vault. */
type VaultNote = {
  /** The path in the vault, with "/" between folders. */
  path: string;
  text: string;
  /** Milliseconds since the epoch; browsers do not give a file's birth time. */
  lastModified: number;
  /** Hex SHA-256 of the file's bytes. */
  sha256: string;
};

export type Vault = {
  notes: VaultNote[];
  /** Every other file, which embeds refer to. */
  otherFiles: VaultFile[];
};

/** What happens to a front-matter field (notes-spec §10, the table). */
export type FieldChoice = "createdAt" | "title" | "tags" | "text" | "drop";

export type ImportOptions = {
  /** The folder whose notes go to the Inbox without a tag. */
  inboxFolder: string;
  /** Folders left out, with everything in them. */
  excludedFolders: ReadonlySet<string>;
  fields: Readonly<Record<string, FieldChoice>>;
  /** The zone dates without an offset are read in, and notes are recorded in. */
  timeZone: string;
};

/** A note imported earlier: its importedFrom, and its text now. */
export type ImportedBefore = { path: string; sha256: string; noteId: string; text: string };

type DateSource = "frontMatter" | "fileName" | "fileTime";

type PlannedNote = {
  path: string;
  sha256: string;
  text: string;
  createdAt: string;
  dateSource: DateSource;
  /** The files its text embeds, saved with it as attachments. */
  attachments: EmbeddedFile[];
};

/**
 * A note imported before attachments existed, from a file that has not
 * changed since, whose embeds become attachment references (notes-spec §10).
 */
type PlannedConversion = { noteId: string; path: string; attachments: EmbeddedFile[] };

type FolderReport = {
  /** "" for the vault's top folder. */
  folder: string;
  /** Markdown files directly in the folder. */
  files: number;
  /** The tag its notes get, or null when they go to the Inbox. */
  tag: string | null;
  /** Set when the folder's name cannot become a tag, so its notes go to the Inbox. */
  invalidTag: boolean;
  inbox: boolean;
  excluded: boolean;
};

type FieldReport = {
  key: string;
  /** What happens to the field: as chosen, or its default. */
  choice: FieldChoice;
  notes: number;
  examples: string[];
  /** Why the field looks like text that only resembles front matter, or null. */
  suspicious: string | null;
};

export type ImportReport = {
  folders: FolderReport[];
  /** Inline tags found in the notes to import, most used first. */
  tags: { tag: string; notes: number }[];
  fields: FieldReport[];
  /** Front-matter lines that are not fields; they are kept as text. */
  otherFrontMatterLines: number;
  dates: Record<DateSource, number>;
  wikilinks: number;
  notesWithWikilinks: number;
  embeds: number;
  /** The distinct files embedded, which become attachments. */
  attachments: { images: number; others: number; bytes: number };
  /** Embeds of other notes, which stay as text. */
  embeddedNotes: number;
  /** Embeds whose file is not in the vault, as `note: target`. */
  unresolvedEmbeds: string[];
  /** Embeds of files larger than an attachment can be, as `note: file`. */
  tooLargeEmbeds: string[];
  emptyNotes: string[];
  largeNotes: string[];
  /** Notes imported before, unchanged, which are skipped. */
  alreadyImported: number;
  /** Notes imported before whose file changed since, which are skipped. */
  changedSinceImport: string[];
};

export type ImportPlan = { notes: PlannedNote[]; conversions: PlannedConversion[]; report: ImportReport };

/** Notes above this size get a warning in the editor (notes-spec §5.5). */
const LARGE_NOTE_BYTES = 256 * 1024;

export const DEFAULT_INBOX_FOLDER = "_INBOX";

const DEFAULT_CHOICES: Record<string, FieldChoice> = { date: "createdAt", created: "createdAt", title: "title", tags: "tags" };

/**
 * The choice a field starts with: by its name, or kept as text when it
 * looks like text that only resembles front matter, so nothing is lost.
 */
function defaultChoice(key: string, suspicious: boolean): FieldChoice {
  return DEFAULT_CHOICES[key.toLowerCase()] ?? (suspicious ? "text" : "drop");
}

type Field = { key: string; value: string; items: string[]; lines: string[] };

type Parsed = { fields: Field[]; otherLines: string[]; body: string };

function withoutExtension(name: string): string {
  return name.replace(/\.[^.]+$/, "");
}

function isWithin(folder: string, ancestor: string): boolean {
  return folder === ancestor || folder.startsWith(`${ancestor}/`);
}

/** A tag segment from a folder name: `Hetzner Servers` → `hetzner-servers`. */
function slug(name: string): string {
  return name
    .toLowerCase()
    .replace(/^_+/, "")
    .replace(/[^\p{L}\p{M}\p{N}]+/gu, "-")
    .replace(/^-+|-+$/g, "");
}

/** The tag a folder becomes, or null when its name cannot be a tag. */
function folderTag(folder: string): string | null {
  return cleanTag(folder.split("/").map(slug).join("/"));
}

/** Splits front matter (a block between `---` lines at the very top) from the body. */
function parse(text: string): Parsed {
  const lines = text.replace(/^﻿/, "").replace(/\r\n?/g, "\n").split("\n");
  if (lines[0] !== "---") return { fields: [], otherLines: [], body: lines.join("\n") };
  const close = lines.findIndex((l, i) => i > 0 && (l === "---" || l === "..."));
  if (close < 0) return { fields: [], otherLines: [], body: lines.join("\n") };
  const fields: Field[] = [];
  const otherLines: string[] = [];
  for (const line of lines.slice(1, close)) {
    if (line.trim() === "") continue;
    // A list item belongs to the field above it, when that has no value.
    const item = /^\s*-(?:\s+(.*))?$/.exec(line);
    const last = fields.at(-1);
    if (item && last && last.value === "") {
      if ((item[1] ?? "") !== "") last.items.push(unquote(item[1]));
      last.lines.push(line);
      continue;
    }
    const field = /^([^\s:#-][^:]*?)\s*:(?:\s+(.*?))?\s*$/.exec(line);
    if (field) {
      const value = field[2] ?? "";
      const list = /^\[(.*)\]$/.exec(value);
      fields.push({
        key: field[1],
        value: list ? "" : unquote(value),
        items: list ? list[1].split(",").map((v) => unquote(v.trim())).filter((v) => v !== "") : [],
        lines: [line],
      });
    } else {
      otherLines.push(line);
    }
  }
  return { fields, otherLines, body: lines.slice(close + 1).join("\n") };
}

function unquote(s: string): string {
  const m = /^"(.*)"$|^'(.*)'$/.exec(s);
  return m ? (m[1] ?? m[2]) : s;
}

function fieldValues(f: Field): string[] {
  return f.items.length > 0 ? f.items : f.value === "" ? [] : [f.value];
}

/** Why a field is probably not meant as front matter, or null. */
function suspicion(f: Field): string | null {
  if (f.value === "" && f.items.length === 0) return "has no value";
  if (!/^[\p{L}_][\p{L}\p{N}_ -]*$/u.test(f.key)) return "unusual name";
  return null;
}

type Wall = { year: number; month: number; day: number; hour: number; minute: number; second: number };

function validWall(w: Wall): boolean {
  const d = new Date(Date.UTC(w.year, w.month - 1, w.day, w.hour, w.minute, w.second));
  return (
    d.getUTCFullYear() === w.year &&
    d.getUTCMonth() === w.month - 1 &&
    d.getUTCDate() === w.day &&
    d.getUTCHours() === w.hour &&
    d.getUTCMinutes() === w.minute &&
    w.year >= 1900
  );
}

// A day without a time is taken as its noon, so it stays on that day in
// every zone a few hours away.
const NOON = { hour: 12, minute: 0, second: 0 };

/**
 * A creation date from front matter: ISO 8601 (a date, or a date and time
 * with or without an offset), or the compact `20210510T173233` with any
 * suffix. Without an offset the time is read in `timeZone`.
 */
function parseDate(value: string, timeZone: string): number | null {
  const compact = /^(\d{4})(\d{2})(\d{2})T(\d{2})(\d{2})(\d{2})/.exec(value);
  if (compact) return wallInstant(compact.slice(1, 7).map(Number), timeZone);
  const iso = /^(\d{4})-(\d{2})-(\d{2})(?:[T ](\d{2}):(\d{2})(?::(\d{2})(?:\.\d+)?)?\s*(Z|[+-]\d{2}:?\d{2})?)?$/i.exec(value.trim());
  if (!iso) return null;
  const [year, month, day] = [iso[1], iso[2], iso[3]].map(Number);
  if (iso[4] === undefined) return wallInstant([year, month, day, NOON.hour, NOON.minute, NOON.second], timeZone);
  const wall = [year, month, day, Number(iso[4]), Number(iso[5]), Number(iso[6] ?? 0)];
  if (iso[7] === undefined) return wallInstant(wall, timeZone);
  const at = wallInstant(wall, "UTC");
  if (at === null) return null;
  if (iso[7].toUpperCase() === "Z") return at;
  const [, sign, h, m] = /([+-])(\d{2}):?(\d{2})/.exec(iso[7])!;
  return at - (sign === "-" ? -1 : 1) * (Number(h) * 60 + Number(m)) * 60_000;
}

function wallInstant([year, month, day, hour, minute, second]: number[], timeZone: string): number | null {
  const wall = { year, month, day, hour, minute, second };
  return validWall(wall) ? zonedInstant(wall, timeZone) : null;
}

/** A date at the start of a file name: `2021-05-10 …`, `20210510…`, or the compact form. */
function fileNameDate(name: string, timeZone: string): number | null {
  const compact = /^(\d{4})(\d{2})(\d{2})T(\d{2})(\d{2})(\d{2})/.exec(name);
  if (compact) return wallInstant(compact.slice(1, 7).map(Number), timeZone);
  const day = /^(\d{4})-?(\d{2})-?(\d{2})(?!\d)/.exec(name);
  return day ? wallInstant([Number(day[1]), Number(day[2]), Number(day[3]), NOON.hour, NOON.minute, NOON.second], timeZone) : null;
}

/** Letters and digits only, lowercased: how titles are compared. */
function comparable(s: string): string {
  return s.toLowerCase().replace(/[^\p{L}\p{N}]+/gu, "");
}

function applyEdit(text: string, edit: TextEdit | null): string {
  if (!edit) return text;
  const chars = Array.from(text);
  return chars.slice(0, edit.from).join("") + edit.insert + chars.slice(edit.to).join("");
}

const WIKILINK = /(?<!!)\[\[[^\]\n]+\]\]/g;

/** Plans the import of a vault with the choices made in its report. */
export function planImport(vault: Vault, options: ImportOptions, before: readonly ImportedBefore[]): ImportPlan {
  const importedBefore = new Map<string, ImportedBefore[]>();
  for (const b of before) {
    if (!importedBefore.has(b.path)) importedBefore.set(b.path, []);
    importedBefore.get(b.path)!.push(b);
  }
  const vaultNotes = vault.notes.filter((n) => !hidden(n.path)).sort((a, b) => (a.path < b.path ? -1 : a.path > b.path ? 1 : 0));
  const resolve = embedResolver(
    vaultNotes.map((n) => n.path),
    vault.otherFiles,
  );

  const excluded = (folder: string) => [...options.excludedFolders].some((f) => isWithin(folder, f));
  const inInbox = (folder: string) => options.inboxFolder !== "" && isWithin(folder, options.inboxFolder);

  const folders = new Map<string, FolderReport>();
  for (const n of vaultNotes) {
    const folder = folderOf(n.path);
    // Every folder on the way is listed, so a parent can be excluded.
    for (let f = folder; ; f = folderOf(f)) {
      if (!folders.has(f)) {
        const tag = f === "" || inInbox(f) ? null : folderTag(f);
        folders.set(f, { folder: f, files: 0, tag, invalidTag: f !== "" && !inInbox(f) && tag === null, inbox: f === "" || inInbox(f), excluded: excluded(f) });
      }
      if (f === "") break;
    }
    folders.get(folder)!.files++;
  }

  const report: ImportReport = {
    folders: [...folders.values()].sort((a, b) => (a.folder < b.folder ? -1 : a.folder > b.folder ? 1 : 0)),
    tags: [],
    fields: [],
    otherFrontMatterLines: 0,
    dates: { frontMatter: 0, fileName: 0, fileTime: 0 },
    wikilinks: 0,
    notesWithWikilinks: 0,
    embeds: 0,
    attachments: { images: 0, others: 0, bytes: 0 },
    embeddedNotes: 0,
    unresolvedEmbeds: [],
    tooLargeEmbeds: [],
    emptyNotes: [],
    largeNotes: [],
    alreadyImported: 0,
    changedSinceImport: [],
  };
  // The notes to import, parsed, and what their fields hold.
  const toImport: { note: VaultNote; parsed: Parsed }[] = [];
  const conversions: PlannedConversion[] = [];
  const attachments = new Map<string, EmbeddedFile>();
  const fieldReports = new Map<string, FieldReport>();
  for (const n of vaultNotes) {
    if (excluded(folderOf(n.path))) continue;
    const earlier = importedBefore.get(n.path);
    const same = earlier?.filter((b) => b.sha256 === n.sha256) ?? [];
    if (same.length > 0) {
      report.alreadyImported++;
      // Its notes get the embeds they still have as text.
      for (const b of same) {
        const edits = changing(b.text, noteEmbeds(b.text, n.path, resolve).conversions);
        if (edits.length === 0) continue;
        const files = embeddedFiles(edits);
        conversions.push({ noteId: b.noteId, path: n.path, attachments: files });
        for (const f of files) attachments.set(f.sha256, f);
      }
      continue;
    }
    if (earlier) {
      report.changedSinceImport.push(n.path);
      continue;
    }
    const parsed = parse(n.text);
    toImport.push({ note: n, parsed });
    for (const f of parsed.fields) {
      let r = fieldReports.get(f.key);
      if (!r) {
        r = { key: f.key, choice: "drop", notes: 0, examples: [], suspicious: null };
        fieldReports.set(f.key, r);
      }
      r.notes++;
      const example = fieldValues(f).join(", ");
      if (example !== "" && r.examples.length < 3 && !r.examples.includes(example)) r.examples.push(example);
      r.suspicious ??= suspicion(f);
    }
  }
  for (const r of fieldReports.values()) r.choice = options.fields[r.key] ?? defaultChoice(r.key, r.suspicious !== null);
  const choice = (key: string): FieldChoice => fieldReports.get(key)!.choice;

  const tagCounts = new Map<string, number>();
  const notes: PlannedNote[] = [];
  for (const { note: n, parsed } of toImport) {
    const folder = folderOf(n.path);
    report.otherFrontMatterLines += parsed.otherLines.length;

    const written = parsed.body.replace(/^\s*\n/, "").trimEnd();
    if (written.trim() === "") report.emptyNotes.push(n.path);
    if (new TextEncoder().encode(n.text).length > LARGE_NOTE_BYTES) report.largeNotes.push(n.path);
    const links = written.match(WIKILINK)?.length ?? 0;
    report.wikilinks += links;
    if (links > 0) report.notesWithWikilinks++;
    const found = noteEmbeds(written, n.path, resolve);
    report.embeds += found.conversions.length + found.notes + found.unresolved.length + found.tooLarge.length;
    report.embeddedNotes += found.notes;
    report.unresolvedEmbeds.push(...found.unresolved.map((t) => `${n.path}: ${t}`));
    report.tooLargeEmbeds.push(...found.tooLarge.map((t) => `${n.path}: ${t}`));
    const files = embeddedFiles(found.conversions);
    for (const f of files) attachments.set(f.sha256, f);
    const body = applyEdits(written, found.conversions);
    for (const tag of new Set(tagOccurrences(body).map((t) => t.tag))) tagCounts.set(tag, (tagCounts.get(tag) ?? 0) + 1);

    // Creation date: front matter, then the file name, then the file's time.
    let created: number | null = null;
    let dateSource: DateSource = "fileTime";
    for (const f of parsed.fields) {
      if (created !== null || choice(f.key) !== "createdAt") continue;
      created = parseDate(fieldValues(f)[0] ?? "", options.timeZone);
      if (created !== null) dateSource = "frontMatter";
    }
    if (created === null) {
      created = fileNameDate(baseName(n.path), options.timeZone);
      if (created !== null) dateSource = "fileName";
    }
    created ??= n.lastModified;
    report.dates[dateSource]++;

    // The title: from front matter if chosen, else the file name, unless
    // the body already starts with it.
    const titleField = parsed.fields.find((f) => choice(f.key) === "title" && fieldValues(f).length > 0);
    const title = (titleField ? fieldValues(titleField).join(" ") : withoutExtension(baseName(n.path))).trim();
    const wanted = comparable(title);
    const addTitle = wanted !== "" && !comparable(derive(body).title).startsWith(wanted);
    const kept = [
      ...parsed.fields.filter((f) => choice(f.key) === "text").map((f) => `${f.key}:${fieldValues(f).length > 0 ? ` ${fieldValues(f).join(", ")}` : ""}`),
      ...parsed.otherLines,
    ];
    let text: string;
    if (addTitle) {
      text = [title, ...kept].join("\n") + (body === "" ? "" : `\n\n${body}`);
    } else {
      // The kept lines go right below the body's first line, its title.
      const firstBreak = body.indexOf("\n");
      const first = firstBreak < 0 ? body : body.slice(0, firstBreak);
      const rest = firstBreak < 0 ? "" : body.slice(firstBreak);
      text = kept.length > 0 ? [first, ...kept].join("\n") + rest : body;
    }

    const tags: string[] = [];
    const tag = inInbox(folder) ? null : folders.get(folder)!.tag;
    if (tag) tags.push(tag);
    for (const f of parsed.fields) {
      if (choice(f.key) !== "tags") continue;
      for (const v of fieldValues(f).flatMap((v) => v.split(/\s+/))) {
        const t = cleanTag(v);
        if (t) tags.push(t);
      }
    }
    for (const t of tags) text = applyEdit(text, addTagEdit(text, t));

    notes.push({ path: n.path, sha256: n.sha256, text, createdAt: zonedTimestamp(created, options.timeZone), dateSource, attachments: files });
  }
  for (const f of attachments.values()) {
    if (isImage(f.type)) report.attachments.images++;
    else report.attachments.others++;
    report.attachments.bytes += f.size;
  }

  report.fields = [...fieldReports.values()].sort((a, b) => b.notes - a.notes || (a.key < b.key ? -1 : 1));
  report.tags = [...tagCounts].map(([tag, count]) => ({ tag, notes: count })).sort((a, b) => b.notes - a.notes || (a.tag < b.tag ? -1 : 1));
  return { notes, conversions, report };
}
