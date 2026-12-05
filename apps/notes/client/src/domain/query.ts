/**
 * Search queries with inline filters (notes-spec §6), and listing notes for
 * a query: filtered, ranked or ordered by date. Pure logic.
 */

import { normalizeTag } from "./derive.js";
import { recencyBoost, tokenize, type SearchIndex } from "./search.js";
import type { NoteRow } from "../storage/note-store.js";

export type Query = {
  terms: string[];
  tags: string[];
  after: string | null;
  before: string | null;
  untagged: boolean;
  filed: boolean;
  trashed: boolean;
};

const DATE = /^\d{4}(-\d{2}(-\d{2})?)?$/;

export function parseQuery(q: string): Query {
  const query: Query = { terms: [], tags: [], after: null, before: null, untagged: false, filed: false, trashed: false };
  for (const part of q.trim().split(/\s+/).filter(Boolean)) {
    const lower = part.toLowerCase();
    if (part.startsWith("#") && part.length > 1) query.tags.push(normalizeTag(part.slice(1).replace(/\/+$/, "")));
    else if (lower.startsWith("after:") && DATE.test(part.slice(6))) query.after = part.slice(6);
    else if (lower.startsWith("before:") && DATE.test(part.slice(7))) query.before = part.slice(7);
    else if (lower === "is:untagged") query.untagged = true;
    else if (lower === "is:filed") query.filed = true;
    else if (lower === "is:trashed") query.trashed = true;
    else query.terms.push(...tokenize(part));
  }
  return query;
}

/** The date a note is listed under: its corrected date, else its creation time. */
export function noteDate(row: NoteRow): string {
  return row.noteDate ?? row.metadata?.createdAt ?? row.modifiedAt;
}

/**
 * The calendar day of a note date, in the time zone the date was written in:
 * the date part of the RFC 3339 timestamp, so days follow the capture's zone.
 */
export function dayOf(timestamp: string): string {
  return timestamp.slice(0, 10);
}

function hasTag(row: NoteRow, tag: string): boolean {
  return row.tags.some((t) => t === tag || t.startsWith(tag + "/"));
}

/** A note is in the Inbox when it has no tag, is not filed and is not trashed. */
export function inInbox(row: NoteRow): boolean {
  return row.tags.length === 0 && !row.filed && !row.trashed;
}

function passes(row: NoteRow, q: Query, trash: boolean): boolean {
  if (row.metadata === null) return false;
  // Trashed notes are listed only in Trash or with is:trashed.
  if (row.trashed !== (q.trashed || trash)) return false;
  if (!q.tags.every((t) => hasTag(row, t))) return false;
  if (q.untagged && row.tags.length > 0) return false;
  if (q.filed && !row.filed) return false;
  const day = dayOf(noteDate(row));
  if (q.after && day.slice(0, q.after.length) <= q.after) return false;
  if (q.before && day.slice(0, q.before.length) >= q.before) return false;
  return true;
}

export type Order = "relevance" | "newest" | "oldest" | "edited";

export type ListOptions = {
  order: Order;
  /** Trash is open: list trashed notes only. */
  trash?: boolean;
  now: number;
  /** When each note was last opened on this device, in milliseconds. */
  opened: Map<string, number>;
};

export type Listed = { row: NoteRow; score: number };

const DAY_MS = 86_400_000;

/**
 * The notes a query lists. With search words, the notes matching all of
 * them, scored; `relevance` orders by score and the other orders by date.
 */
export function listNotes(rows: Iterable<NoteRow>, index: SearchIndex, q: Query, options: ListOptions): Listed[] {
  const all = new Map<string, NoteRow>();
  for (const r of rows) all.set(r.noteId, r);
  let listed: Listed[];
  if (q.terms.length > 0) {
    listed = [];
    for (const [id, s] of index.score(q.terms)) {
      const row = all.get(id);
      if (!row || !passes(row, q, options.trash ?? false)) continue;
      const modified = (options.now - Date.parse(row.modifiedAt)) / DAY_MS;
      const openedAt = options.opened.get(id);
      const opened = openedAt === undefined ? Infinity : (options.now - openedAt) / DAY_MS;
      listed.push({ row, score: s * recencyBoost(Math.max(modified, 0), Math.max(opened, 0)) });
    }
  } else {
    listed = [...all.values()].filter((row) => passes(row, q, options.trash ?? false)).map((row) => ({ row, score: 0 }));
  }
  const byDate = (r: NoteRow) => Date.parse(noteDate(r));
  const tieBreak = (a: Listed, b: Listed) => (a.row.noteId < b.row.noteId ? -1 : a.row.noteId > b.row.noteId ? 1 : 0);
  switch (q.terms.length > 0 ? options.order : options.order === "relevance" ? "newest" : options.order) {
    case "relevance":
      listed.sort((a, b) => b.score - a.score || tieBreak(a, b));
      break;
    case "oldest":
      listed.sort((a, b) => byDate(a.row) - byDate(b.row) || tieBreak(a, b));
      break;
    case "edited":
      listed.sort((a, b) => Date.parse(b.row.modifiedAt) - Date.parse(a.row.modifiedAt) || tieBreak(a, b));
      break;
    default:
      listed.sort((a, b) => byDate(b.row) - byDate(a.row) || tieBreak(b, a));
  }
  return listed;
}

/** A short plain excerpt of a note's text after its title line, around its first match. */
export function snippet(text: string, terms: string[], length = 170): string {
  const lines = text.split("\n");
  const titleLine = lines.findIndex((l) => l.trim() !== "");
  const plain = lines
    .slice(titleLine + 1)
    .join(" ")
    // An attachment reads as its name (notes-spec §11).
    .replace(/!?\[([^\]\n]*)\]\(attachments\/[0-9a-f]{64}[^)\s]*\)/g, "$1")
    .replace(/[*`>_[\]]+|^#+\s|\s#+\s/g, " ")
    .replace(/\s+/g, " ")
    .trim();
  if (plain === "") return "";
  let at = 0;
  if (terms.length > 0) {
    for (const m of plain.matchAll(/[\p{L}\p{N}]+/gu)) {
      const w = tokenize(m[0])[0] ?? "";
      if (terms.some((t) => w.startsWith(t))) {
        at = Math.max(0, m.index - 50);
        break;
      }
    }
  }
  return (at > 0 ? "…" : "") + plain.slice(at, at + length) + (plain.length > at + length ? "…" : "");
}
