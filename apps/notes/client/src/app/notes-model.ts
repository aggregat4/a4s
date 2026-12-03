/**
 * What the UI reads (notes-spec §5.4): the stored note rows, a search index
 * over them and when each note was last opened on this device. It is a cache
 * of the database, updated with the rows each save returns and with what
 * other tabs announce; it is never written back.
 */

import { SearchIndex } from "../domain/search.js";
import type { NoteRow, NoteStore } from "../storage/note-store.js";

const OPENED_PREFIX = "opened:";

export class NotesModel {
  readonly index = new SearchIndex();
  private readonly byId = new Map<string, NoteRow>();
  private readonly openedAt = new Map<string, number>();
  private readonly listeners = new Set<(changed: string[]) => void>();

  constructor(private readonly store: NoteStore) {}

  /** Reads every row and the opened times. */
  async load(): Promise<void> {
    const [rows, opened] = await Promise.all([this.store.rows(), this.store.metaEntries<number>(OPENED_PREFIX)]);
    for (const [id, at] of opened) this.openedAt.set(id, at);
    this.apply(rows);
  }

  /** Reads every row again, for changes another tab saved without telling. */
  async reload(): Promise<void> {
    this.apply(await this.store.rows());
  }

  /** Reads the given rows again, after another tab saved them. */
  async reloadRows(noteIds: string[]): Promise<void> {
    const rows = await Promise.all(noteIds.map((id) => this.store.row(id)));
    this.apply(rows.filter((r): r is NoteRow => r !== undefined));
  }

  /**
   * Takes in rows read from the database or returned by a save. Rows older
   * than the ones held are ignored, so an out-of-order reload cannot undo a
   * newer save. Listeners hear only of rows that changed.
   */
  apply(rows: NoteRow[]): void {
    const changed: string[] = [];
    for (const row of rows) {
      const held = this.byId.get(row.noteId);
      if (held && held.revision >= row.revision) continue;
      this.byId.set(row.noteId, row);
      if (row.metadata === null) this.index.remove(row.noteId);
      else this.index.update({ id: row.noteId, title: row.title, tags: row.tags, text: row.text });
      changed.push(row.noteId);
    }
    if (changed.length > 0) for (const l of this.listeners) l(changed);
  }

  /** Called with the ids of changed rows, after the model holds them. */
  subscribe(listener: (changed: string[]) => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  rows(): Iterable<NoteRow> {
    return this.byId.values();
  }

  row(noteId: string): NoteRow | undefined {
    return this.byId.get(noteId);
  }

  /** When each note was last opened on this device, in milliseconds. */
  opened(): Map<string, number> {
    return this.openedAt;
  }

  /** Records that a note was opened now. Not synced (notes-spec §6). */
  markOpened(noteId: string, at: number): Promise<void> {
    this.openedAt.set(noteId, at);
    return this.store.setMeta(OPENED_PREFIX + noteId, at);
  }
}
