/**
 * Tag suggestions for Inbox triage (notes-spec §9): the tags of the notes
 * most like the one being sorted. Pure logic.
 */

import type { SearchIndex } from "./search.js";
import type { NoteRow } from "../storage/note-store.js";

const MIN_SHARE = 0.25;

/**
 * Up to `limit` tags for a note, best first: each similar note that exists
 * and is not in Trash adds its similarity to each of its tags. Ties go by
 * name; tags the note has already are left out, and so are tags scoring
 * less than a quarter of the best, which common words alone bring in.
 */
export function suggestTags(index: SearchIndex, rowOf: (noteId: string) => NoteRow | undefined, note: NoteRow, limit = 5): string[] {
  const scores = new Map<string, number>();
  for (const [id, similarity] of index.similar(`${note.title} ${note.text}`, note.noteId)) {
    const row = rowOf(id);
    if (!row || row.metadata === null || row.trashed) continue;
    for (const tag of row.tags) if (!note.tags.includes(tag)) scores.set(tag, (scores.get(tag) ?? 0) + similarity);
  }
  const best = Math.max(0, ...scores.values());
  return [...scores]
    .filter(([, score]) => score >= best * MIN_SHARE)
    .sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0))
    .slice(0, limit)
    .map(([tag]) => tag);
}
