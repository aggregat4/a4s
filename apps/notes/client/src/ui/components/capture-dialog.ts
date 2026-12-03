import { html, nothing, render } from "lit";
import type { Session } from "../../app/session.js";
import { captureMetadata } from "../../domain/capture.js";
import { derive } from "../../domain/derive.js";
import type { NoteRow, NoteStore } from "../../storage/note-store.js";
import { dateTimeLabel } from "../format.js";
import { localTimestamp } from "../../shared/time.js";

const DRAFT_ID = "capture";
const DRAFT_SAVE_MS = 300;

export type CaptureSetup = {
  session: Session;
  store: NoteStore;
  device: string;
  /** Where capture was opened from, recorded as the note's context. */
  context: () => string;
  /** A note was saved. */
  onCreated: (row: NoteRow) => void;
};

/**
 * The capture sheet (notes-spec §8): an empty text field, focused at once,
 * with the metadata the note will get and the tags found so far. Its text is
 * kept as a draft in IndexedDB, so it survives closing the sheet and
 * restarting the app; saving the note deletes the draft in the same
 * transaction.
 */
export class CaptureDialogElement extends HTMLElement {
  private setupValue!: CaptureSetup;
  private text = "";
  private draftTimer: ReturnType<typeof setTimeout> | undefined;
  private draftSaving: Promise<void> = Promise.resolve();
  /** The text the stored draft has, or will have once its save lands. */
  private draftText = "";
  private saving = false;
  private error = "";

  /** Called once, after the element is in the page. */
  setup(setup: CaptureSetup): void {
    this.setupValue = setup;
    this.renderView();
  }

  private get dialog(): HTMLDialogElement {
    return this.querySelector("dialog")!;
  }

  private get field(): HTMLTextAreaElement {
    return this.querySelector("textarea")!;
  }

  get isOpen(): boolean {
    return this.dialog.open;
  }

  async open(): Promise<void> {
    if (this.dialog.open) return;
    this.error = "";
    this.renderView();
    this.dialog.showModal();
    this.field.focus();
    // The draft arrives a moment later; keep anything typed meanwhile.
    const draft = await this.setupValue.store.draft(DRAFT_ID).catch(() => undefined);
    if (draft && this.text === "") {
      this.draftText = draft.text;
      this.text = draft.text;
      this.field.value = draft.text;
      this.field.setSelectionRange(draft.text.length, draft.text.length);
    }
    this.renderView();
  }

  close(): void {
    this.saveDraftNow();
    this.dialog.close();
  }

  private input(): void {
    this.text = this.field.value;
    this.renderView();
    clearTimeout(this.draftTimer);
    this.draftTimer = setTimeout(() => this.saveDraftNow(), DRAFT_SAVE_MS);
  }

  private saveDraftNow(): void {
    clearTimeout(this.draftTimer);
    this.draftTimer = undefined;
    if (this.text === this.draftText) return;
    this.draftText = this.text;
    const draft = { id: DRAFT_ID, text: this.text, context: this.setupValue.context(), updatedAt: localTimestamp(new Date()) };
    const save = () => this.setupValue.store.saveDraft(draft).catch((err: unknown) => console.error("draft not saved", err));
    this.draftSaving = this.draftSaving.then(save);
  }

  private async save(event?: Event): Promise<void> {
    event?.preventDefault();
    if (this.saving) return;
    const text = this.text;
    if (text.trim() === "") {
      this.close();
      return;
    }
    this.saving = true;
    // A draft save that lands after the note was created would bring the
    // draft back, so pending draft saves finish first.
    clearTimeout(this.draftTimer);
    await this.draftSaving;
    const { session, device, context } = this.setupValue;
    try {
      const metadata = captureMetadata({ now: session.now(), device, context: context() });
      const row = await session.createNote(metadata, text, DRAFT_ID);
      // The save deleted the draft.
      this.text = "";
      this.draftText = "";
      this.field.value = "";
      this.dialog.close();
      this.setupValue.onCreated(row);
    } catch (err) {
      console.error(err);
      this.error = "The note could not be saved. Your text is kept here.";
    } finally {
      this.saving = false;
      this.renderView();
    }
  }

  private keydown(event: KeyboardEvent): void {
    if (event.key === "Enter" && (event.ctrlKey || event.metaKey)) void this.save(event);
  }

  private renderView(): void {
    const setup = this.setupValue;
    const tags = derive(this.text).tags;
    const now = localTimestamp(setup.session.now());
    render(
      html`<dialog class="capture" aria-label="New note" @close=${() => this.saveDraftNow()}>
        <form method="dialog" @submit=${(e: Event) => void this.save(e)}>
          <textarea
            name="text"
            aria-label="Note text"
            placeholder="What's on your mind? Add #tags inline, or leave it for the Inbox."
            @input=${() => this.input()}
            @keydown=${(e: KeyboardEvent) => this.keydown(e)}
          ></textarea>
          <p class="capture-stamp">
            ${dateTimeLabel(now)} · ${Intl.DateTimeFormat().resolvedOptions().timeZone} · ${setup.device} ·
            ${tags.length > 0 ? tags.map((t) => `#${t}`).join(" ") : "goes to the Inbox"}
          </p>
          ${this.error ? html`<p class="capture-error" role="alert">${this.error}</p>` : nothing}
          <div class="capture-actions">
            <button type="button" @click=${() => this.close()}>Close <kbd>Esc</kbd></button>
            <button type="submit" class="primary" ?disabled=${this.saving}>
              Save <span class="key-hint"><kbd>Ctrl</kbd>+<kbd>Enter</kbd></span>
            </button>
          </div>
        </form>
      </dialog>`,
      this,
    );
  }
}

customElements.define("a4-capture-dialog", CaptureDialogElement);
