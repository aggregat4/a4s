/**
 * The app's addresses (notes-spec §9): which view an address names, and the
 * address of a view. Pure logic.
 *
 *   /                   All notes
 *   /inbox              the Inbox
 *   /tags/<tag path>    the notes of a tag and the tags below it
 *   /trash              Trash
 *   /notes/<noteId>     a note
 *   /notes/<noteId>/write  a note in writer mode
 *   /new                a new note, started in All notes (the manifest's shortcut)
 *   ?q=<query>          a search, on any of them
 *
 * A note's address does not name the list it was opened from; history
 * keeps that in its state.
 */

import { normalizeTag } from "../domain/derive.js";

/** A collection of notes. A tag's is written as the capture context names it (notes-spec §4.3). */
export type Scope = "all" | "inbox" | "trash" | `tag:${string}`;

export type Route = {
  scope: Scope;
  query: string;
  noteId: string | null;
  /** Whether the note is open in writer mode. */
  writing: boolean;
};

/** What the app keeps in each history entry. */
export type HistoryState = {
  scope: Scope;
  /** How many entries the app added before this one in this tab. */
  depth: number;
};

const NOTE_PATH = /^\/notes\/([^/]+)(\/write)?$/;

/** Opening the app here starts a new note; the address then becomes the note's. */
export const NEW_NOTE_PATH = "/new";
const TAG_PATH = /^\/tags\/(.+)$/;

/** The tag a scope is, or null for All notes and the Inbox. */
export function scopeTag(scope: Scope): string | null {
  return scope.startsWith("tag:") ? scope.slice(4) : null;
}

/** A tag path as written in an address, or null if it is not one. */
function tagOf(written: string): string | null {
  let parts: string[];
  try {
    parts = written.split("/").map(decodeURIComponent);
  } catch {
    return null;
  }
  if (parts.some((p) => p === "")) return null;
  return normalizeTag(parts.join("/"));
}

function isScope(scope: unknown): scope is Scope {
  return scope === "all" || scope === "inbox" || scope === "trash" || (typeof scope === "string" && scope.startsWith("tag:") && scope.length > 4);
}

/** The view an address names, or null for an address that is not the app's. */
export function parseRoute(url: URL, state: Partial<HistoryState> | null): Route | null {
  const query = url.searchParams.get("q") ?? "";
  if (url.pathname === "/" || url.pathname === NEW_NOTE_PATH) return { scope: "all", query, noteId: null, writing: false };
  if (url.pathname === "/inbox") return { scope: "inbox", query, noteId: null, writing: false };
  if (url.pathname === "/trash") return { scope: "trash", query, noteId: null, writing: false };
  const tag = TAG_PATH.exec(url.pathname);
  if (tag) {
    const path = tagOf(tag[1]);
    return path === null ? null : { scope: `tag:${path}`, query, noteId: null, writing: false };
  }
  const note = NOTE_PATH.exec(url.pathname);
  if (note) return { scope: isScope(state?.scope) ? state.scope : "all", query, noteId: decodeURIComponent(note[1]), writing: note[2] !== undefined };
  return null;
}

/** The address of a view: its path and query. */
export function routeAddress(route: Route): string {
  const tag = scopeTag(route.scope);
  const path =
    route.noteId !== null
      ? `/notes/${encodeURIComponent(route.noteId)}${route.writing ? "/write" : ""}`
      : tag !== null
        ? `/tags/${tag.split("/").map(encodeURIComponent).join("/")}`
        : route.scope === "inbox" || route.scope === "trash"
          ? `/${route.scope}`
          : "/";
  return route.query === "" ? path : `${path}?${new URLSearchParams({ q: route.query }).toString()}`;
}

/** The page title of a view; `noteTitle` is the open note's, if it has one. */
export function routeTitle(route: Route, noteTitle: string | undefined): string {
  const tag = scopeTag(route.scope);
  const search = route.query.trim() === "" ? null : `“${route.query.trim()}”`;
  const name =
    route.noteId !== null
      ? noteTitle
      : tag !== null
        ? search
          ? `${search} in #${tag}`
          : `#${tag}`
        : route.scope === "trash"
          ? search
            ? `${search} in Trash`
            : "Trash"
          : (search ?? (route.scope === "inbox" ? "Inbox" : undefined));
  return name ? `${name} – A4 Notes` : "A4 Notes";
}
