/**
 * One app session: a browser tab from page load to close, with an actor id
 * of its own (notes-spec §4.6), editing notes in the shared database.
 */

import { RgaDocument, ROOT_ID, type ElementId, type Operation } from "../crdt/rga.js";
import type { LocalRegistryOperation, Metadata } from "../crdt/registry.js";
import { newActorId, newNoteId } from "../shared/ids.js";
import { localTimestamp } from "../shared/time.js";
import type { NoteRow, NoteStore } from "../storage/note-store.js";

/** How long typing may go unsaved before a save starts (notes-spec §5.3). */
const SAVE_DELAY_MS = 300;

export type SaveStatus = "saved" | "unsaved" | "failed";

/**
 * Called with the rows a save changed, once it has committed: the tab
 * updates its own lists and tells the other tabs (see TabChannel).
 */
export type SavedListener = (rows: NoteRow[]) => void;

export type SessionOptions = {
  now?: () => Date;
  onSaved?: SavedListener;
  /** Defaults to SAVE_DELAY_MS; tests use 0 to save on the next turn. */
  saveDelayMs?: number;
};

export class Session {
  readonly actorId = newActorId();
  // The saved state of a note does not record the sequence numbers of this
  // session's deletes, so a note opened again continues from here.
  private readonly nextSequences = new Map<string, number>();
  readonly now: () => Date;
  readonly onSaved: SavedListener;
  readonly saveDelayMs: number;

  constructor(
    readonly store: NoteStore,
    options: SessionOptions = {},
  ) {
    this.now = options.now ?? (() => new Date());
    this.onSaved = options.onSaved ?? (() => undefined);
    this.saveDelayMs = options.saveDelayMs ?? SAVE_DELAY_MS;
  }

  wallTime(): string {
    return localTimestamp(this.now());
  }

  /** Opens a note for editing, with what the database holds for it. */
  async openNote(noteId: string): Promise<OpenNote> {
    const state = await this.store.crdtState(noteId);
    const next = this.nextSequences.get(noteId) ?? 1;
    const doc = RgaDocument.loadState(this.actorId, state ?? new RgaDocument("").exportState(), next);
    return new OpenNote(this, noteId, doc);
  }

  /** Records how far a note's sequence numbers got in this session. */
  rememberSequence(noteId: string, next: number): void {
    this.nextSequences.set(noteId, Math.max(next, this.nextSequences.get(noteId) ?? 1));
  }

  /**
   * Creates a note with its capture metadata and text in one save. With a
   * draft id, the draft is deleted in the same transaction.
   */
  async createNote(metadata: Metadata, text: string, draftId?: string): Promise<NoteRow> {
    const noteId = newNoteId(this.now().getTime());
    const doc = new RgaDocument(this.actorId);
    const ops = text === "" ? [] : [doc.insert(ROOT_ID, text)];
    const { rows } = await this.store.saveLocal({
      actorId: this.actorId,
      notes: [{ noteId, ops }],
      registry: [{ type: "createNote", noteId, metadata }],
      wallTime: this.wallTime(),
      removeDraft: draftId,
    });
    this.rememberSequence(noteId, doc.nextSequenceNumber());
    this.onSaved(rows);
    return rows.find((r) => r.noteId === noteId)!;
  }

  /** Saves registry changes, such as moving a note to Trash. */
  async changeRegistry(ops: LocalRegistryOperation[]): Promise<NoteRow[]> {
    const { rows } = await this.store.saveLocal({ actorId: this.actorId, registry: ops, wallTime: this.wallTime() });
    this.onSaved(rows);
    return rows;
  }
}

/**
 * A note open for editing. Edits apply to the note in memory at once and
 * are saved in batches: at most SAVE_DELAY_MS after the first unsaved edit,
 * or at once on flush(). Operations stay queued until their save commits.
 */
export class OpenNote {
  private queued: Operation[] = [];
  private saving: Promise<void> = Promise.resolve();
  private timer: ReturnType<typeof setTimeout> | undefined;
  private statusValue: SaveStatus = "saved";
  private readonly listeners = new Set<(s: SaveStatus) => void>();

  constructor(
    private readonly session: Session,
    readonly noteId: string,
    private readonly doc: RgaDocument,
  ) {}

  text(): string {
    return this.doc.visibleText();
  }

  /** Changes whenever the text changes, by local edits or merged saves. */
  revision(): number {
    return this.doc.revision();
  }

  status(): SaveStatus {
    return this.statusValue;
  }

  onStatus(listener: (s: SaveStatus) => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  /**
   * Replaces the code points [from, to) with `insert` and schedules a save.
   * Returns the operations it made.
   */
  replace(from: number, to: number, insert: string): Operation[] {
    const ops: Operation[] = [];
    if (to > from) {
      const targets: ElementId[] = [];
      for (let i = from; i < to; i++) {
        const id = this.doc.elementAtOffset(i);
        if (!id) throw new RangeError(`offset ${i} is outside the text`);
        targets.push(id);
      }
      ops.push(this.doc.delete(targets));
    }
    if (insert !== "") {
      const after = from === 0 ? ROOT_ID : this.doc.elementAtOffset(from - 1);
      if (!after) throw new RangeError(`offset ${from} is outside the text`);
      ops.push(this.doc.insert(after, insert));
    }
    if (ops.length > 0) {
      this.session.rememberSequence(this.noteId, this.doc.nextSequenceNumber());
      this.queued.push(...ops);
      this.setStatus("unsaved");
      this.timer ??= setTimeout(() => void this.flush().catch(() => undefined), this.session.saveDelayMs);
    }
    return ops;
  }

  /**
   * Saves every queued edit now. Resolves once it is committed; rejects,
   * keeping the edits queued, when the save fails.
   */
  flush(): Promise<void> {
    clearTimeout(this.timer);
    this.timer = undefined;
    const save = () => this.saveQueued();
    this.saving = this.saving.then(save, save);
    return this.saving;
  }

  /**
   * Merges what the database holds for the note, as saved by other tabs.
   * Returns whether the text changed.
   */
  async refresh(): Promise<boolean> {
    const state = await this.session.store.crdtState(this.noteId);
    if (!state) return false;
    const before = this.doc.revision();
    this.doc.mergeState(state);
    return this.doc.revision() !== before;
  }

  private async saveQueued(): Promise<void> {
    if (this.queued.length === 0) return;
    const batch = this.queued.slice();
    let saved: { rows: NoteRow[] };
    try {
      saved = await this.session.store.saveLocal({
        actorId: this.session.actorId,
        notes: [{ noteId: this.noteId, ops: batch }],
        wallTime: this.session.wallTime(),
      });
    } catch (err) {
      this.setStatus("failed");
      throw err;
    }
    this.queued.splice(0, batch.length);
    this.setStatus(this.queued.length === 0 ? "saved" : "unsaved");
    this.session.onSaved(saved.rows);
  }

  private setStatus(s: SaveStatus): void {
    if (s === this.statusValue) return;
    this.statusValue = s;
    for (const l of this.listeners) l(s);
  }
}
