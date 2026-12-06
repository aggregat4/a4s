/**
 * One app session: a browser tab from page load to close, with an actor id
 * of its own (notes-spec §4.6), editing notes in the shared database.
 */

import { RgaDocument, ROOT_ID, type ElementId, type Operation, type RgaState } from "../crdt/rga.js";
import { attachmentReference, MAX_ATTACHMENT_BYTES, sha256Hex } from "../domain/attachments.js";
import type { LocalRegistryOperation, Metadata } from "../crdt/registry.js";
import { newActorId, newNoteId } from "../shared/ids.js";
import { localTimestamp } from "../shared/time.js";
import type { TextEdit } from "../domain/tag-edits.js";
import type { NoteRow, NoteStore, RestoreRequired } from "../storage/note-store.js";

/** How long typing may go unsaved before a save starts (notes-spec §5.3). */
const SAVE_DELAY_MS = 300;

export type SaveStatus = "saved" | "unsaved" | "failed";

/** An attachment to save, named by the SHA-256 of its bytes. */
type StoredAttachment = { hash: string; type: string; bytes: ArrayBuffer };

/** A file to attach to a note. */
export type AttachedFile = { name: string; type: string; bytes: ArrayBuffer };

/** A file over the attachment limit (notes-spec §11). */
export class AttachmentTooLarge extends Error {
  constructor(readonly name: string) {
    super(`${name} is larger than 16 MB`);
  }
}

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
    return new OpenNote(this, noteId, this.document(noteId, state), null);
  }

  /**
   * Starts a new note. Nothing is saved until it has text: its first save
   * creates it, with the capture metadata `metadataAt` gives for the time
   * of its first edit. A new note left empty leaves nothing behind.
   */
  newNote(metadataAt: (now: Date) => Metadata): OpenNote {
    const noteId = newNoteId(this.now().getTime());
    return new OpenNote(this, noteId, this.document(noteId, undefined), metadataAt);
  }

  private document(noteId: string, state: RgaState | undefined): RgaDocument {
    return RgaDocument.loadState(this.actorId, state ?? new RgaDocument("").exportState(), this.nextSequence(noteId));
  }

  /** Where this session's next op on a note starts. */
  nextSequence(noteId: string): number {
    return this.nextSequences.get(noteId) ?? 1;
  }

  /** Records how far a note's sequence numbers got in this session. */
  rememberSequence(noteId: string, next: number): void {
    this.nextSequences.set(noteId, Math.max(next, this.nextSequences.get(noteId) ?? 1));
  }

  /**
   * Creates a note with its capture metadata, text and the attachments it
   * embeds in one save, as an import does. The text counts as written when
   * the note was created, so the note shows no later edit. A share comes
   * with the id its note gets.
   */
  async createNote(metadata: Metadata, text: string, attachments: StoredAttachment[] = [], noteId = newNoteId(this.now().getTime())): Promise<NoteRow> {
    const doc = new RgaDocument(this.actorId);
    const ops = text === "" ? [] : [doc.insert(ROOT_ID, text)];
    const { rows } = await this.store.saveLocal({
      actorId: this.actorId,
      notes: [{ noteId, ops }],
      registry: [{ type: "createNote", noteId, metadata }],
      attachments,
      wallTime: metadata.createdAt,
    });
    this.rememberSequence(noteId, doc.nextSequenceNumber());
    this.onSaved(rows);
    return rows.find((r) => r.noteId === noteId)!;
  }

  /**
   * Edits a saved note, as typing would, and saves the attachments the
   * edits embed with them. `edit` gives the edits, in code points, for the
   * note's text as saved; they are saved at once.
   */
  editNote(noteId: string, edit: (text: string) => { edits: TextEdit[]; attachments: StoredAttachment[] }): Promise<void> {
    return this.editNotes([noteId], edit);
  }

  /**
   * Edits saved notes as editNote does, all in one save: none of the edits
   * is saved without the others. A note open in this tab takes them in with
   * its refresh().
   */
  async editNotes(noteIds: string[], edit: (text: string, noteId: string) => { edits: TextEdit[]; attachments: StoredAttachment[] }): Promise<void> {
    const notes: { noteId: string; ops: Operation[] }[] = [];
    const attachments = new Map<string, StoredAttachment>();
    for (const noteId of noteIds) {
      const doc = this.document(noteId, await this.store.crdtState(noteId));
      const change = edit(doc.visibleText(), noteId);
      for (const a of change.attachments) attachments.set(a.hash, a);
      // From the end, so each edit's offsets still hold.
      const ops = [...change.edits].sort((a, b) => b.from - a.from).flatMap((e) => replaceText(doc, e.from, e.to, e.insert));
      if (ops.length === 0) continue;
      this.rememberSequence(noteId, doc.nextSequenceNumber());
      notes.push({ noteId, ops });
    }
    if (notes.length === 0) return;
    const { rows } = await this.store.saveLocal({ actorId: this.actorId, notes, attachments: [...attachments.values()], wallTime: this.wallTime() });
    this.onSaved(rows);
  }

  /** Restores purged notes this device has edits to, into Trash (notes-spec §4.5). */
  async restorePurged(asked: RestoreRequired[]): Promise<boolean> {
    const rows = await this.store.restorePurged(this.actorId, asked, this.wallTime());
    if (rows.length > 0) this.onSaved(rows);
    return rows.length > 0;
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

  // For a new note that is not saved yet: its capture metadata, fixed at
  // its first edit. Null once the note exists.
  private create: { metadataAt: (now: Date) => Metadata; metadata: Metadata | null } | null;

  constructor(
    private readonly session: Session,
    readonly noteId: string,
    private readonly doc: RgaDocument,
    metadataAt: ((now: Date) => Metadata) | null,
  ) {
    this.create = metadataAt ? { metadataAt, metadata: null } : null;
  }

  /** Whether this is a new note that has not been saved yet. */
  isNew(): boolean {
    return this.create !== null;
  }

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
    const ops = replaceText(this.doc, from, to, insert);
    if (ops.length > 0) {
      if (this.create && this.create.metadata === null) this.create.metadata = this.create.metadataAt(this.session.now());
      this.session.rememberSequence(this.noteId, this.doc.nextSequenceNumber());
      this.queued.push(...ops);
      this.setStatus("unsaved");
      this.timer ??= setTimeout(() => void this.flush().catch(() => undefined), this.session.saveDelayMs);
    }
    return ops;
  }

  /**
   * Saves a file to embed and returns the Markdown that embeds it, for the
   * editor to insert. The file is saved first, so it is on this device
   * before any edit that refers to it (notes-spec §11).
   */
  async addAttachment(file: AttachedFile): Promise<string> {
    if (file.bytes.byteLength > MAX_ATTACHMENT_BYTES) throw new AttachmentTooLarge(file.name);
    const hash = await sha256Hex(file.bytes);
    const type = file.type || "application/octet-stream";
    await this.session.store.saveLocal({ actorId: this.session.actorId, attachments: [{ hash, type, bytes: file.bytes }], wallTime: this.session.wallTime() });
    return attachmentReference(hash, type, file.name);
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
   * Merges what the database holds for the note, as saved by other tabs or
   * by this session's editNotes. Returns whether the text changed.
   */
  async refresh(): Promise<boolean> {
    const state = await this.session.store.crdtState(this.noteId);
    if (!state) return false;
    const before = this.doc.revision();
    this.doc.mergeState(state);
    // This session's edits elsewhere used sequence numbers up to there; an
    // op of its own with one of them again would be dropped as a repeat.
    this.doc.continueFrom(this.session.nextSequence(this.noteId));
    return this.doc.revision() !== before;
  }

  private async saveQueued(): Promise<void> {
    if (this.queued.length === 0) return;
    const create = this.create;
    // A new note is created only once it has text. Its edits so far stay
    // queued, as later edits refer to them.
    if (create && this.doc.visibleText() === "") return;
    const batch = this.queued.slice();
    let saved: { rows: NoteRow[] };
    try {
      saved = await this.session.store.saveLocal({
        actorId: this.session.actorId,
        notes: [{ noteId: this.noteId, ops: batch }],
        registry: create ? [{ type: "createNote", noteId: this.noteId, metadata: create.metadata! }] : undefined,
        wallTime: this.session.wallTime(),
      });
    } catch (err) {
      this.setStatus("failed");
      throw err;
    }
    this.queued.splice(0, batch.length);
    this.create = null;
    this.setStatus(this.queued.length === 0 ? "saved" : "unsaved");
    this.session.onSaved(saved.rows);
  }

  private setStatus(s: SaveStatus): void {
    if (s === this.statusValue) return;
    this.statusValue = s;
    for (const l of this.listeners) l(s);
  }
}

/** Replaces the code points [from, to) of a document with `insert`; returns the operations it made. */
function replaceText(doc: RgaDocument, from: number, to: number, insert: string): Operation[] {
  const ops: Operation[] = [];
  if (to > from) {
    const targets: ElementId[] = [];
    for (let i = from; i < to; i++) {
      const id = doc.elementAtOffset(i);
      if (!id) throw new RangeError(`offset ${i} is outside the text`);
      targets.push(id);
    }
    ops.push(doc.delete(targets));
  }
  if (insert !== "") {
    const after = from === 0 ? ROOT_ID : doc.elementAtOffset(from - 1);
    if (!after) throw new RangeError(`offset ${from} is outside the text`);
    ops.push(doc.insert(after, insert));
  }
  return ops;
}
