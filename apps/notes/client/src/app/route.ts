/**
 * The app's addresses (notes-spec §9): which view an address names, and the
 * address of a view. Pure logic.
 *
 *   /                 All notes
 *   /inbox            the Inbox
 *   /notes/<noteId>   a note
 *   ?q=<query>        a search, on any of them
 *
 * A note's address does not name the list it was opened from; history
 * keeps that in its state.
 */

export type Scope = "all" | "inbox";

export type Route = {
  scope: Scope;
  query: string;
  noteId: string | null;
};

/** What the app keeps in each history entry. */
export type HistoryState = {
  scope: Scope;
  /** How many entries the app added before this one in this tab. */
  depth: number;
};

const NOTE_PATH = /^\/notes\/([^/]+)$/;

/** The view an address names, or null for an address that is not the app's. */
export function parseRoute(url: URL, state: Partial<HistoryState> | null): Route | null {
  const query = url.searchParams.get("q") ?? "";
  if (url.pathname === "/") return { scope: "all", query, noteId: null };
  if (url.pathname === "/inbox") return { scope: "inbox", query, noteId: null };
  const note = NOTE_PATH.exec(url.pathname);
  if (note) return { scope: state?.scope === "inbox" ? "inbox" : "all", query, noteId: decodeURIComponent(note[1]) };
  return null;
}

/** The address of a view: its path and query. */
export function routeAddress(route: Route): string {
  const path = route.noteId !== null ? `/notes/${encodeURIComponent(route.noteId)}` : route.scope === "inbox" ? "/inbox" : "/";
  return route.query === "" ? path : `${path}?${new URLSearchParams({ q: route.query }).toString()}`;
}

/** The page title of a view; `noteTitle` is the open note's, if it has one. */
export function routeTitle(route: Route, noteTitle: string | undefined): string {
  const name =
    route.noteId !== null
      ? noteTitle
      : route.query.trim() !== ""
        ? `“${route.query.trim()}”`
        : route.scope === "inbox"
          ? "Inbox"
          : undefined;
  return name ? `${name} – A4 Notes` : "A4 Notes";
}
