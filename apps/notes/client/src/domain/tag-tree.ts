/**
 * The tag tree (notes-spec §4.2): every tag of the notes that are not in
 * Trash, as a tree of `/`-separated paths, each with the number of distinct
 * notes in its subtree. Pure logic.
 */

import type { NoteRow } from "../storage/note-store.js";

export type TagNode = {
  /** The last part of the path, as shown in the tree. */
  name: string;
  path: string;
  /** Distinct notes tagged with this path or one below it. */
  count: number;
  children: TagNode[];
};

/** Names are sorted the same way on every machine, letters before their accented forms. */
const collator = new Intl.Collator("en", { numeric: true });

type Building = { name: string; path: string; notes: Set<string>; children: Map<string, Building> };

/** The tag tree of the notes that exist and are not in Trash, sorted by name at each level. */
export function tagTree(rows: Iterable<NoteRow>): TagNode[] {
  const root = new Map<string, Building>();
  for (const row of rows) {
    if (row.metadata === null || row.trashed) continue;
    for (const tag of row.tags) {
      let level = root;
      let path = "";
      for (const name of tag.split("/")) {
        path = path === "" ? name : `${path}/${name}`;
        let node = level.get(name);
        if (!node) {
          node = { name, path, notes: new Set(), children: new Map() };
          level.set(name, node);
        }
        node.notes.add(row.noteId);
        level = node.children;
      }
    }
  }
  const done = (level: Map<string, Building>): TagNode[] =>
    [...level.values()]
      .sort((a, b) => collator.compare(a.name, b.name) || (a.name < b.name ? -1 : a.name > b.name ? 1 : 0))
      .map((n) => ({ name: n.name, path: n.path, count: n.notes.size, children: done(n.children) }));
  return done(root);
}

/** The paths above a tag, from the top: `a/b/c` has `a` and `a/b`. */
export function ancestors(path: string): string[] {
  const parts = path.split("/");
  return parts.slice(0, -1).map((_, i) => parts.slice(0, i + 1).join("/"));
}

/** Whether a note carries a tag or one below it. */
export function hasTag(row: Pick<NoteRow, "tags">, tag: string): boolean {
  return row.tags.some((t) => t === tag || t.startsWith(tag + "/"));
}
