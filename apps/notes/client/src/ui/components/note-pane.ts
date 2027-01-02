import { html, nothing, render } from "lit";
import type { AttachmentFiles } from "../../app/attachment-files.js";
import type { NotesModel } from "../../app/notes-model.js";
import { AttachmentTooLarge, type OpenNote, type SaveStatus, type Session } from "../../app/session.js";
import type { Metadata } from "../../crdt/registry.js";
import type { NoteRow } from "../../storage/note-store.js";
import { dayOf, inInbox, noteDate } from "../../domain/query.js";
import { onWritingChoices, setTypeface, setWritingFocus, typeface, writingFocus, type Typeface, type WritingFocus } from "../../app/writing-choices.js";
import { suggestTags } from "../../domain/suggest.js";
import { addTagEdit, cleanTag, removeTagEdits } from "../../domain/tag-edits.js";
import { onDay } from "../../shared/time.js";
import { NoteEditor, type NoteLink } from "../editor/note-editor.js";
import { followVisibleArea } from "../visible-area.js";
import { contextLabel, dateLabel, dateTimeLabel } from "../format.js";

/** Notes larger than this get a visible warning (notes-spec §5.5). */
const LARGE_NOTE_BYTES = 256 * 1024;
/** How long to wait before saving again after a save failed. */
const RETRY_MS = 3000;
/** In writer mode, the pointer moves this far, in pixels, before the controls come back: a nudge of the desk is less. */
const POINTER_SLACK = 24;

/**
 * Whether a note was changed after it was written: its first save comes a
 * moment after its creation time, which is not an edit worth showing.
 */
function edited(row: NoteRow): boolean {
  return row.metadata !== null && Date.parse(row.modifiedAt) - Date.parse(row.metadata.createdAt) >= 60_000;
}

const STATUS: Record<SaveStatus, string> = {
  saved: "Saved",
  unsaved: "Saving…",
  failed: "Not saved yet. Trying again…",
};

/**
 * The save status. Saving and saved are a check mark, faint while edits
 * wait and full once they are saved, so typing does not make words flicker;
 * their words are for screen readers and the tooltip. A failed save says so.
 */
function saveStatus(status: SaveStatus | null) {
  const words = status ? STATUS[status] : "";
  const title = status && status !== "failed" ? words : "";
  const content = status === "failed" ? words : html`<span class="visually-hidden">${words}</span>`;
  return html`<p class="save-status" role="status" data-status=${status ?? "none"} title=${title}>${content}</p>`;
}

/**
 * The open note, under a bar with the way back and the note's controls
 * (notes-spec §9). Details shows its tags, its capture metadata and Move to
 * Trash; where there is room beside the text, they always show. Edits go to
 * the session's OpenNote, which saves them; the status says "Saved" only once
 * a save has committed.
 */
export class NotePaneElement extends HTMLElement {
  private session!: Session;
  private model!: NotesModel;
  private note: OpenNote | null = null;
  private editor: NoteEditor | null = null;
  private status: SaveStatus | null = null;
  private link: NoteLink | null = null;
  private files!: AttachmentFiles;
  /** Why the last files could not be attached, until the next try. */
  private attachError: string | null = null;
  private retry: ReturnType<typeof setTimeout> | undefined;
  private unsubscribe: (() => void) | null = null;
  // Opening is asynchronous; only the latest request may show its note.
  private opening = 0;
  /** Focus asked for while the note was still opening. */
  private focusWanted: "start" | "end" | null = null;
  /** For a new note: the metadata it will get, to show before it exists. */
  private newPreview: Metadata | null = null;
  /** A note asked for that this device does not have (notes-spec §9). */
  private missing: string | null = null;
  /** Set by the shell while the Inbox is open: a note in it is sorted here (notes-spec §9). */
  private triageOn = false;
  /** Whether the note's date is being changed. */
  private editingDate = false;
  /** Which of Move to Trash and Remove from all devices is asking for confirmation. */
  private confirming: "trash" | "purge" | null = null;

  /** While Details is open: ends the listeners that close it. */
  private details: AbortController | null = null;

  /** Writer mode (notes-spec §9): what undoes its listeners, and the note's words when it started. */
  private writer: { stop: () => void; words: number } | null = null;
  /** Whether writer mode's choices show on a phone, where a button opens them. */
  private choicesOpen = false;
  /** How far the pointer has moved since the last key. */
  private moved = 0;

  /** Called once, after the element is in the page. */
  setup(session: Session, model: NotesModel, files: AttachmentFiles): void {
    this.session = session;
    this.model = model;
    this.files = files;
    this.classList.add("note-pane");
    const unsubscribeModel = model.subscribe((ids) => {
      if (!this.note || !ids.includes(this.note.noteId)) return;
      if (this.model.row(this.note.noteId)?.purged) void this.removed();
      else this.renderView();
    });
    const unsubscribeFiles = files.onArrive(() => this.editor?.refreshAttachments());
    const unsubscribeChoices = onWritingChoices(() => this.choicesChanged());
    this.unsubscribe = () => {
      unsubscribeChoices();
      unsubscribeModel();
      unsubscribeFiles();
    };
    this.renderView();
  }

  disconnectedCallback(): void {
    this.unsubscribe?.();
    this.unsubscribe = null;
    this.details?.abort();
    this.writer?.stop();
  }

  /**
   * Attaches files at a position, in UTF-16 offsets, each on a line of its
   * own (notes-spec §11). A file over the limit is left out and named.
   */
  private async attachFiles(files: File[], at: number): Promise<void> {
    const note = this.note;
    if (!note) return;
    const references: string[] = [];
    const refused: string[] = [];
    for (const file of files) {
      try {
        references.push(await note.addAttachment({ name: file.name, type: file.type, bytes: await file.arrayBuffer() }));
      } catch (err) {
        if (!(err instanceof AttachmentTooLarge)) throw err;
        refused.push(file.name);
      }
    }
    this.attachError = refused.length > 0 ? `${refused.join(", ")} ${refused.length === 1 ? "is" : "are"} larger than 16 MB, so ${refused.length === 1 ? "it was" : "they were"} not attached.` : null;
    if (note === this.note && references.length > 0) this.editor?.insertOwnLines(references.join("\n"), at);
    this.renderView();
  }

  private chooseFiles(event: Event): void {
    const input = event.target as HTMLInputElement;
    const files = Array.from(input.files ?? []);
    input.value = "";
    if (files.length > 0 && this.editor) void this.attachFiles(files, this.editor.cursor());
  }

  get noteId(): string | null {
    return this.note?.noteId ?? null;
  }

  /** Shows a note, or none. Edits to the note shown before are saved first. */
  async show(noteId: string | null, terms: string[]): Promise<void> {
    if (noteId === this.noteId) {
      this.editor?.setTerms(terms);
      return;
    }
    // A note this device does not have yet: opening it would start an
    // empty one under its id. It opens once a sync brings it.
    const row = noteId !== null ? this.model.row(noteId) : undefined;
    const missing = noteId !== null && (row === undefined || row.purged === true) ? noteId : null;
    if (missing !== null && missing === this.missing) return;
    const request = ++this.opening;
    // Opening reads the stored note, so it waits for the previous note's
    // edits: they may be to this note.
    await this.close();
    this.missing = missing;
    if (noteId === null || missing !== null) {
      this.focusWanted = null;
      this.renderView();
      return;
    }
    const note = await this.session.openNote(noteId);
    if (request !== this.opening) return;
    this.attach(note, terms);
    void this.model.markOpened(noteId, Date.now());
  }

  /**
   * Shows a new, empty note with the cursor in it, at once, so a phone
   * keyboard opens with it. Returns its id. The note is saved, and so
   * created, once it has text (notes-spec §8).
   */
  startNew(metadataAt: (now: Date) => Metadata): string {
    ++this.opening;
    void this.close();
    const note = this.session.newNote(metadataAt);
    this.newPreview = metadataAt(this.session.now());
    this.attach(note, []);
    this.focusEditor();
    return note.noteId;
  }

  private attach(note: OpenNote, terms: string[]): void {
    this.note = note;
    this.status = null;
    note.onStatus((s) => this.statusChanged(note, s));
    this.renderView();
    this.editor = new NoteEditor(this.querySelector<HTMLElement>(".note-editor")!, {
      text: note.text(),
      terms,
      onEdit: (edits) => {
        try {
          for (const e of edits) note.replace(e.from, e.to, e.insert);
        } catch (err) {
          // The editor and the note disagree, which is a bug: show the note.
          console.error(err);
          this.editor?.setText(note.text());
        }
      },
      onLink: (link) => {
        if (JSON.stringify(link) === JSON.stringify(this.link)) return;
        this.link = link;
        this.renderView();
      },
      onBlur: () => void this.flush(),
      onWriting: () => this.setTyping(true),
      attachments: {
        imageUrl: (hash) => this.files.imageUrl(hash),
        fileInfo: (hash) => this.files.info(hash),
        preview: (hash, extension) => this.files.preview(hash, extension),
        open: (hash, name) => this.files.download(hash, name),
      },
      onFiles: (files, at) => void this.attachFiles(files, at),
      covered: () => ({ top: this.heightOf(".note-head"), bottom: this.heightOf(".link-bar") }),
    });
    if (this.writer) {
      this.writer.words = this.words();
      this.startWriting();
    }
    if (this.focusWanted) this.focusEditor(this.focusWanted === "end");
  }

  private heightOf(selector: string): number {
    return this.querySelector<HTMLElement>(selector)?.offsetHeight ?? 0;
  }

  /** Focuses the editor, now or as soon as the note being opened is shown. */
  focusEditor(atEnd = false): void {
    if (!this.editor) {
      this.focusWanted = atEnd ? "end" : "start";
      return;
    }
    this.focusWanted = null;
    if (atEnd) this.editor.focusEnd();
    else this.editor.focus();
  }

  /**
   * Writer mode (notes-spec §9): the open note alone, in larger text. While
   * the user types, only the text shows; moving the pointer, scrolling or
   * touching brings the controls back.
   */
  set writing(on: boolean) {
    if (on === (this.writer !== null)) return;
    if (!on) {
      this.writer!.stop();
      this.writer = null;
      this.choicesOpen = false;
      this.setTyping(false);
      this.renderView();
      this.editor?.setWriting(false);
      return;
    }
    this.showDetails(false);
    const look = () => this.setTyping(false);
    const move = (e: PointerEvent) => {
      if (e.pointerType === "touch") return;
      this.moved += Math.abs(e.movementX) + Math.abs(e.movementY);
      if (this.moved > POINTER_SLACK) look();
    };
    const focusIn = (e: FocusEvent) => {
      if ((e.target as HTMLElement).closest(".writer-controls, .writer-done")) look();
    };
    const stopFollowing = followVisibleArea(document.documentElement);
    const recentre = () => this.hasTyping() && this.editor?.centre();
    const listening = new AbortController();
    const { signal } = listening;
    this.addEventListener("pointermove", move, { signal });
    this.addEventListener("wheel", look, { signal, passive: true });
    this.addEventListener("touchmove", look, { signal, passive: true });
    this.addEventListener("focusin", focusIn, { signal });
    window.addEventListener("resize", recentre, { signal });
    window.visualViewport?.addEventListener("resize", recentre, { signal });
    this.writer = {
      words: this.words(),
      stop: () => {
        listening.abort();
        stopFollowing();
      },
    };
    this.renderView();
    if (this.editor) this.startWriting();
  }

  /** Puts the open note's editor in writer mode, ready to type. */
  private startWriting(): void {
    this.editor?.setWriting(true);
    this.focusEditor();
    this.setTyping(true);
  }

  /** Whether the editor has the focus. */
  get editing(): boolean {
    return this.editor?.hasFocus() ?? false;
  }

  private hasTyping(): boolean {
    return this.hasAttribute("data-typing");
  }

  private setTyping(typing: boolean): void {
    this.moved = 0;
    this.toggleAttribute("data-typing", typing && this.writer !== null && this.note !== null);
  }

  private words(): number {
    return (this.note && this.model.row(this.note.noteId)?.wordCount) ?? 0;
  }

  /** Shows writer mode's choices, changed here or in another tab. */
  private choicesChanged(): void {
    if (!this.writer) return;
    this.renderView();
    this.editor?.centre();
  }

  private leaveWriting(): void {
    this.dispatchEvent(new CustomEvent("leave-writing", { bubbles: true }));
  }

  /** Writer mode's controls: one line below the text. */
  private writerControls(status: SaveStatus | null) {
    const words = this.words();
    const added = words - (this.writer?.words ?? 0);
    const choice = (value: string, label: string, chosen: string) => html`<option value=${value} ?selected=${value === chosen}>${label}</option>`;
    return html`<section class="writer-controls" aria-label="Writer mode" ?data-choices=${this.choicesOpen}>
      <button type="button" class="writer-back" aria-keyshortcuts="Escape" @click=${() => this.leaveWriting()}>← Notes <kbd>Esc</kbd></button>
      <div class="writer-choices" id="writer-choices">
        <label
          >Focus
          <select
            @change=${(e: Event) => {
              setWritingFocus((e.target as HTMLSelectElement).value as WritingFocus);
              this.choicesChanged();
            }}
          >
            ${choice("paragraph", "Paragraph", writingFocus())} ${choice("sentence", "Sentence", writingFocus())} ${choice("off", "Off", writingFocus())}
          </select></label
        >
        <label
          >Typeface
          <select
            @change=${(e: Event) => {
              setTypeface((e.target as HTMLSelectElement).value as Typeface);
              this.choicesChanged();
            }}
          >
            ${choice("system", "System", typeface())} ${choice("serif", "Serif", typeface())} ${choice("mono", "Mono", typeface())}
          </select></label
        >
      </div>
      <p class="writer-words">${words} ${words === 1 ? "word" : "words"}${added > 0 ? ` · ${added} new` : ""}</p>
      ${saveStatus(status)}
      <button
        type="button"
        class="writer-options"
        aria-expanded=${this.choicesOpen ? "true" : "false"}
        aria-controls="writer-choices"
        @click=${() => {
          this.choicesOpen = !this.choicesOpen;
          this.renderView();
        }}
      >
        Options
      </button>
    </section>`;
  }

  /** Saves unsaved edits now. */
  flush(): Promise<void> {
    return this.note?.flush().catch(() => undefined) ?? Promise.resolve();
  }

  /** Merges what other tabs saved to the open note. */
  async refresh(): Promise<void> {
    const note = this.note;
    if (!note || !(await note.refresh())) return;
    if (note === this.note) this.editor?.setText(note.text());
  }

  /**
   * The open note was removed from all devices, by another tab or device:
   * it closes, saving its last edits, which bring it back into Trash
   * (notes-spec §4.5).
   */
  private async removed(): Promise<void> {
    const noteId = this.noteId;
    ++this.opening;
    await this.close();
    this.missing = noteId;
    this.renderView();
  }

  /** Closes the note shown; resolves once its edits are saved. */
  private async close(): Promise<void> {
    clearTimeout(this.retry);
    const note = this.note;
    this.editor?.destroy();
    this.editor = null;
    this.note = null;
    this.link = null;
    this.attachError = null;
    this.confirming = null;
    this.editingDate = false;
    this.newPreview = null;
    this.showDetails(false);
    this.setTyping(false);
    if (note) await note.flush().catch(() => undefined);
  }

  private statusChanged(note: OpenNote, s: SaveStatus): void {
    if (note !== this.note) return;
    this.status = s;
    clearTimeout(this.retry);
    if (s === "failed") this.retry = setTimeout(() => void this.flush(), RETRY_MS);
    this.renderView();
  }

  private addTag(event: SubmitEvent): void {
    event.preventDefault();
    const form = event.target as HTMLFormElement;
    const input = form.elements.namedItem("tag") as HTMLInputElement;
    const tag = cleanTag(input.value);
    if (!tag || !this.editor) {
      input.setCustomValidity(input.value.trim() === "" ? "" : "Tags start with a letter and have no spaces.");
      input.reportValidity();
      return;
    }
    this.applyTag(tag);
    input.value = "";
  }

  /** Whether the Inbox is open, so its notes show the triage controls. */
  set triage(on: boolean) {
    if (on === this.triageOn) return;
    this.triageOn = on;
    this.renderView();
  }

  /** The open note, if it is one to sort: saved, and in the Inbox while the Inbox is open. */
  private triaging(): NoteRow | undefined {
    const row = this.note && !this.note.isNew() ? this.model.row(this.note.noteId) : undefined;
    return this.triageOn && row?.metadata && inInbox(row) ? row : undefined;
  }

  /**
   * A triage key, when the controls show: 1–5 apply a suggestion, t goes to
   * the tag field, f files, s skips and d moves to Trash. Returns whether it
   * was one.
   */
  triageKey(key: string): boolean {
    const row = this.triaging();
    if (!row) return false;
    if (/^[1-5]$/.test(key)) {
      const tag = suggestTags(this.model.index, (id) => this.model.row(id), row)[Number(key) - 1];
      if (tag !== undefined) void this.sortWith(() => this.tagNote(tag));
      return tag !== undefined;
    }
    switch (key) {
      case "t":
        this.querySelector<HTMLInputElement>(".triage-form input")?.focus();
        return true;
      case "f":
        void this.sortWith(() => this.fileNote());
        return true;
      case "s":
        this.sorted(true);
        return true;
      case "d":
        void this.sortWith(() => this.setTrashed(true));
        return true;
    }
    return false;
  }

  /** Runs a triage action, then asks the shell for the next note. */
  private async sortWith(action: () => Promise<void>): Promise<void> {
    await action();
    this.sorted(false);
  }

  private sorted(skipped: boolean): void {
    this.dispatchEvent(new CustomEvent("triaged", { detail: { skipped }, bubbles: true }));
  }

  /** Adds a tag to the open note and resolves once it is saved. */
  private async tagNote(tag: string): Promise<void> {
    if (!this.editor) return;
    const edit = addTagEdit(this.editor.text(), tag);
    if (edit) this.editor.edit([edit]);
    await this.flush();
  }

  /** Files the open note without a tag (notes-spec §4.4). */
  private async fileNote(): Promise<void> {
    const note = this.note;
    if (!note) return;
    await this.flush();
    await this.session.changeRegistry([{ type: "setFiled", noteId: note.noteId, filed: true }]);
  }

  private submitTriageTag(event: SubmitEvent): void {
    event.preventDefault();
    const input = (event.target as HTMLFormElement).elements.namedItem("tag") as HTMLInputElement;
    const tag = cleanTag(input.value);
    if (!tag) {
      input.setCustomValidity(input.value.trim() === "" ? "Type a tag, or file the note without one." : "Tags start with a letter and have no spaces.");
      input.reportValidity();
      return;
    }
    input.value = "";
    void this.sortWith(() => this.tagNote(tag));
  }

  /** The triage controls above a note in the Inbox: their first row never moves; suggestions wrap below. */
  private triageControls(row: NoteRow) {
    const suggestions = suggestTags(this.model.index, (id) => this.model.row(id), row);
    const tags = new Set<string>();
    for (const r of this.model.rows()) if (r.metadata && !r.trashed) for (const t of r.tags) tags.add(t);
    return html`<section class="triage" aria-label="Sort the Inbox">
      <form class="triage-form" @submit=${(e: SubmitEvent) => this.submitTriageTag(e)}>
        <input
          name="tag"
          list="triage-tags"
          placeholder="Tag this note"
          aria-label="Tag this note"
          aria-keyshortcuts="t"
          autocomplete="off"
          autocapitalize="none"
          @input=${(e: Event) => (e.target as HTMLInputElement).setCustomValidity("")}
        />
        <datalist id="triage-tags">${[...tags].sort().map((t) => html`<option value=${t}></option>`)}</datalist>
        <button type="submit">Tag &amp; next</button>
        <button type="button" aria-keyshortcuts="f" @click=${() => void this.sortWith(() => this.fileNote())}>File without tag <kbd>f</kbd></button>
        <button type="button" aria-keyshortcuts="s" @click=${() => this.sorted(true)}>Skip <kbd>s</kbd></button>
        <button type="button" aria-keyshortcuts="d" @click=${() => void this.sortWith(() => this.setTrashed(true))}>Move to Trash <kbd>d</kbd></button>
      </form>
      ${suggestions.length > 0
        ? html`<ul class="suggestions" aria-label="Suggested tags">
            ${suggestions.map(
              (t, i) => html`<li>
                <button type="button" class="tag-suggestion" aria-label=${`Tag ${t}`} title=${`#${t}`} aria-keyshortcuts=${String(i + 1)} @click=${() => void this.sortWith(() => this.tagNote(t))}>
                  <kbd>${i + 1}</kbd> #${t}
                </button>
              </li>`,
            )}
          </ul>`
        : nothing}
    </section>`;
  }

  private applyTag(tag: string): void {
    if (!this.editor) return;
    const edit = addTagEdit(this.editor.text(), tag);
    if (edit) this.editor.edit([edit]);
    void this.flush();
  }

  private removeTag(tag: string): void {
    if (!this.editor) return;
    this.editor.edit(removeTagEdits(this.editor.text(), tag));
    void this.flush();
  }

  /** Moves the open note to Trash, or back out of it (notes-spec §4.4). It stays open. */
  private async setTrashed(trashed: boolean): Promise<void> {
    const note = this.note;
    if (!note) return;
    this.confirming = null;
    await this.flush();
    await this.session.changeRegistry([{ type: "setTrashed", noteId: note.noteId, trashed }]);
    // The note says that it is in Trash, which Details would cover.
    this.showDetails(false);
    this.renderView();
  }

  /** Removes the open note, which is in Trash, from all devices (notes-spec §4.5), and closes it. */
  private async purge(): Promise<void> {
    const note = this.note;
    if (!note) return;
    ++this.opening;
    await this.close();
    await this.session.changeRegistry([{ type: "purgeNote", noteId: note.noteId }]);
    this.renderView();
    this.dispatchEvent(new CustomEvent("note-removed", { bubbles: true }));
  }

  /** Asks to confirm Move to Trash or Remove from all devices in place, or stops asking. */
  private ask(which: "trash" | "purge" | null): void {
    const asked = this.confirming;
    this.confirming = which;
    this.renderView();
    if (which !== null) this.querySelector<HTMLButtonElement>(".confirm-yes")?.focus();
    else this.querySelector<HTMLButtonElement>(asked === "purge" ? ".purge-ask" : ".trash-ask")?.focus();
  }

  /**
   * Lists the open note under another day (notes-spec §4.4), at the time of
   * day it is listed at now; its creation day, or null, lists it there again.
   */
  private async setDate(day: string | null): Promise<void> {
    const note = this.note;
    const row = note ? this.model.row(note.noteId) : undefined;
    if (!note || !row?.metadata) return;
    const date = day === null || day === dayOf(row.metadata.createdAt) ? null : onDay(noteDate(row), day, row.metadata.timeZone);
    this.editDate(false);
    if (date !== row.noteDate) await this.session.changeRegistry([{ type: "setNoteDate", noteId: note.noteId, date }]);
  }

  private editDate(editing: boolean): void {
    this.editingDate = editing;
    this.renderView();
    this.querySelector<HTMLElement>(editing ? ".date-form input" : ".date-change")?.focus();
  }

  private submitDate(event: SubmitEvent): void {
    event.preventDefault();
    const input = (event.target as HTMLFormElement).elements.namedItem("date") as HTMLInputElement;
    if (input.value !== "") void this.setDate(input.value);
  }

  /** The note's date, with a control to change it. */
  private dateItem(row: NoteRow) {
    const date = noteDate(row);
    if (this.editingDate) {
      return html`<form
        class="date-form"
        @submit=${(e: SubmitEvent) => this.submitDate(e)}
        @keydown=${(e: KeyboardEvent) => {
          if (e.key !== "Escape") return;
          e.stopPropagation();
          this.editDate(false);
        }}
      >
        <input type="date" name="date" aria-label="Note date" required value=${dayOf(date)} />
        <button type="submit">Save</button>
        ${row.noteDate !== null ? html`<button type="button" @click=${() => void this.setDate(null)}>Use created date</button>` : nothing}
        <button type="button" @click=${() => this.editDate(false)}>Cancel</button>
      </form>`;
    }
    return html`${dateLabel(date)}${row.noteDate !== null ? " (corrected)" : ""}
      <button type="button" class="date-change" aria-label="Change date" @click=${() => this.editDate(true)}>Change</button>`;
  }

  /** Move to Trash, or for a note in Trash, Remove from all devices: each asks first, in place. */
  private trashAction(trashed: boolean) {
    const which = trashed ? "purge" : "trash";
    if (this.confirming === which) {
      return html`<span class="confirm-remove">
        <span>${trashed ? "Remove this note from all devices? A device with unsynced edits to it can bring it back into Trash." : "Move this note to Trash?"}</span>
        <button type="button" class="danger confirm-yes" @click=${() => void (trashed ? this.purge() : this.setTrashed(true))}>
          ${trashed ? "Remove from all devices" : "Move to Trash"}
        </button>
        <button type="button" @click=${() => this.ask(null)}>Cancel</button>
      </span>`;
    }
    return trashed
      ? html`<button type="button" class="purge-ask" @click=${() => this.ask("purge")}>Remove from all devices…</button>`
      : html`<button type="button" class="trash-ask" @click=${() => this.ask("trash")}>Move to Trash…</button>`;
  }

  /**
   * Opens or closes Details. It closes at Escape, and once the user goes on
   * elsewhere. Where Details always shows, this changes nothing to see.
   */
  private showDetails(open: boolean): void {
    if (open === (this.details !== null)) return;
    this.details?.abort();
    this.details = null;
    this.confirming = null;
    this.editingDate = false;
    if (open) {
      this.details = new AbortController();
      const { signal } = this.details;
      const leave = (e: Event) => {
        if ((e.target as Element).closest?.(".note-details, .details-button")) return;
        this.showDetails(false);
        this.renderView();
      };
      document.addEventListener("pointerdown", leave, { signal });
      document.addEventListener("focusin", leave, { signal });
    }
  }

  private toggleDetails(): void {
    this.showDetails(this.details === null);
    this.renderView();
  }

  private detailsKey(event: KeyboardEvent): void {
    if (event.key !== "Escape" || this.details === null) return;
    event.preventDefault();
    this.toggleDetails();
    this.querySelector<HTMLElement>(".details-button")?.focus();
  }

  private openTag(tag: string): void {
    this.showDetails(false);
    this.renderView();
    this.dispatchEvent(new CustomEvent("open-tag", { detail: tag, bubbles: true }));
  }

  /**
   * The note's date and save status, and the tag a new note was started in.
   * It goes above the text or, where there is room, in the bar; the styles
   * show one of the two.
   */
  private noteLine(row: NoteRow | undefined, offered: string | null, status: SaveStatus | null) {
    const date = row?.metadata ? noteDate(row) : null;
    return html`<div class="note-line">
      ${date !== null
        ? html`<time class="note-day" datetime=${dayOf(date)}>${dateLabel(date)}</time>`
        : html`<span class="note-day">${offered !== null ? "New note" : "New note, for the Inbox"}</span>`}
      ${saveStatus(status)}
      ${offered !== null
        ? html`<button type="button" class="tag-offer" aria-label=${`Add tag ${offered}`} title=${`#${offered}`} @click=${() => this.applyTag(offered)}>+ #${offered}</button>`
        : nothing}
    </div>`;
  }

  /** The bar over the note: the way back where the note has the window, then the note's controls. */
  private noteHead(row: NoteRow | undefined, offered: string | null, status: SaveStatus | null) {
    const open = this.details !== null;
    return html`<div class="note-head column-head" ?data-empty=${this.note === null}>
      <button type="button" class="back" @click=${() => this.dispatchEvent(new CustomEvent("show-list", { bubbles: true }))}>← Notes</button>
      ${this.note !== null
        ? html`${this.noteLine(row, offered, status)}
            <div class="note-controls">
              <button type="button" class="attach" @click=${() => this.querySelector<HTMLInputElement>(".attach-input")?.click()}>Attach</button>
              <input type="file" class="attach-input" multiple hidden @change=${(e: Event) => this.chooseFiles(e)} />
              <button
                type="button"
                class="details-button"
                aria-expanded=${open ? "true" : "false"}
                aria-controls="note-details"
                @click=${() => this.toggleDetails()}
                @keydown=${(e: KeyboardEvent) => this.detailsKey(e)}
              >
                Details
              </button>
              <button type="button" class="write" aria-keyshortcuts="w" title="Write (w)" @click=${() => this.dispatchEvent(new CustomEvent("start-writing", { bubbles: true }))}>Write</button>
            </div>`
        : nothing}
    </div>`;
  }

  /** The note's tags, its capture metadata and the way to Trash. */
  private noteDetails(row: NoteRow | undefined, preview: Metadata | null) {
    const meta = row?.metadata;
    return html`<section class="note-details" id="note-details" aria-label="Details" ?data-open=${this.details !== null} @keydown=${(e: KeyboardEvent) => this.detailsKey(e)}>
      <div class="details-panel">
        <ul class="note-tags" aria-label="Tags">
          ${(row?.tags ?? []).map(
            (t) => html`<li class="tag-chip">
              <button type="button" class="tag-link" title=${`#${t}`} @click=${() => this.openTag(t)}>#${t}</button
              ><button type="button" class="tag-remove" aria-label=${`Remove tag ${t}`} @click=${() => this.removeTag(t)}>×</button>
            </li>`,
          )}
          <li>
            <form class="tag-add" @submit=${(e: SubmitEvent) => this.addTag(e)}>
              <input
                name="tag"
                placeholder="Add tag"
                aria-label="Add tag"
                autocomplete="off"
                autocapitalize="none"
                @input=${(e: Event) => (e.target as HTMLInputElement).setCustomValidity("")}
              />
            </form>
          </li>
        </ul>
        ${meta
          ? html`<dl class="note-meta">
              <div><dt>Date</dt><dd>${this.dateItem(row!)}</dd></div>
              <div><dt>Created</dt><dd>${dateTimeLabel(meta.createdAt)}</dd></div>
              ${edited(row!)
                ? html`<div><dt>Edited</dt><dd>${dateTimeLabel(row!.modifiedAt)}</dd></div>`
                : nothing}
              <div><dt>Time zone</dt><dd>${meta.timeZone}</dd></div>
              <div><dt>Device</dt><dd>${meta.device}</dd></div>
              ${meta.importedFrom
                ? html`<div><dt>Imported from</dt><dd>${meta.importedFrom.path}</dd></div>`
                : meta.source === "share"
                  ? html`<div><dt>From</dt><dd>Shared from another app</dd></div>`
                  : meta.context
                  ? html`<div><dt>From</dt><dd>${contextLabel(meta.context)}</dd></div>`
                  : nothing}
              <div><dt>Words</dt><dd>${row!.wordCount}</dd></div>
            </dl>`
          : preview
            ? html`<p class="note-meta">
                New note, saved once you write. ${preview.timeZone} · ${preview.device} · Without tags it goes to the
                Inbox.
              </p>`
            : nothing}
        ${meta ? this.trashAction(row!.trashed) : nothing}
      </div>
    </section>`;
  }

  private renderView(): void {
    this.toggleAttribute("data-writing", this.writer !== null);
    this.dataset.focus = writingFocus();
    this.dataset.typeface = typeface();
    const row = this.note ? this.model.row(this.note.noteId) : undefined;
    const meta = row?.metadata;
    // A new note says nothing about saving until it exists.
    const status = this.note && !this.note.isNew() ? this.status : null;
    const preview = meta ? null : this.newPreview;
    // A note started in a tag is offered that tag (notes-spec §8).
    const context = (meta ?? preview)?.context ?? "";
    const offered = context.startsWith("tag:") && !(row?.tags ?? []).includes(context.slice(4)) ? context.slice(4) : null;
    const triage = this.triaging();
    const large = row !== undefined && row.text.length * 3 > LARGE_NOTE_BYTES && new TextEncoder().encode(row.text).length > LARGE_NOTE_BYTES;
    render(
      html`
        ${this.writer ? html`<div class="writer-head"><button type="button" class="writer-done" @click=${() => this.leaveWriting()}>Done</button></div>` : nothing}
        ${this.noteHead(row, offered, status)}
        ${this.note !== null ? this.noteDetails(row, preview) : nothing}
        <div class="empty-note" ?hidden=${this.note !== null}>
          ${this.missing !== null
            ? this.model.row(this.missing)?.purged
              ? html`<p>This note was removed from all devices.</p>`
              : html`<p>This note is not on this device. It opens here once it arrives with a sync.</p>`
            : html`<p>Press <kbd>/</kbd> to search, <kbd>n</kbd> for a new note.</p>`}
        </div>
        <article class="note" ?hidden=${this.note === null} aria-label="Note" ?data-sorting=${triage !== undefined}>
          ${this.note !== null ? this.noteLine(row, offered, status) : nothing}
          ${triage ? this.triageControls(triage) : nothing}
          ${row?.trashed
            ? html`<p class="trash-notice">
                This note is in Trash.
                <button type="button" @click=${() => void this.setTrashed(false)}>Restore</button>
              </p>`
            : nothing}
          ${large ? html`<p class="large-note">This note is larger than 256 KB, so editing it may be slow.</p>` : nothing}
          ${this.attachError ? html`<p class="attach-error" role="alert">${this.attachError}</p>` : nothing}
          <div class="note-editor"></div>
        </article>
        ${this.link !== null && "url" in this.link
          ? html`<p class="link-bar"><a class="open-link" href=${this.link.url} target="_blank" rel="noopener noreferrer">Open link ↗</a></p>`
          : nothing}
        ${this.writer ? this.writerControls(status) : nothing}
      `,
      this,
    );
  }
}

customElements.define("a4-note-pane", NotePaneElement);
