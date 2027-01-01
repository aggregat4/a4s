import { html, nothing, render, type TemplateResult } from "lit";
import type { AttachmentFiles } from "../../app/attachment-files.js";
import type { NotesModel } from "../../app/notes-model.js";
import type { Session } from "../../app/session.js";
import type { SyncStatus } from "../../app/sync.js";
import { signInUrl } from "../../app/account.js";
import { NEW_NOTE_PATH, parseRoute, routeAddress, routeTitle, scopeTag, type HistoryState, type Route, type Scope } from "../../app/route.js";
import { dayOf, inInbox, listNotes, noteDate, parseQuery, snippet, type Listed, type Order } from "../../domain/query.js";
import { matchRanges } from "../../domain/search.js";
import { ancestors, hasTag, tagTree, type TagNode } from "../../domain/tag-tree.js";
import { captureMetadata } from "../../domain/capture.js";
import { cleanTag, renamedTag, renameTagEdits } from "../../domain/tag-edits.js";
import type { NoteRow } from "../../storage/note-store.js";
import { isInputMethodKey } from "../../shared/input-method.js";
import { dateLabel, dayLabel, monthLabel, timeLabel } from "../format.js";
import { download, exportArchive } from "../../app/export.js";
import "./import-dialog.js";
import type { ImportDialogElement } from "./import-dialog.js";
import "./note-pane.js";
import "./settings-dialog.js";
import "./shortcuts-dialog.js";
import type { ShortcutsDialogElement } from "./shortcuts-dialog.js";
import type { SettingsDialogElement, SettingsSetup } from "./settings-dialog.js";
import type { NotePaneElement } from "./note-pane.js";

type OrderChoice = "auto" | Order;

/** The list shows this many notes, and more on request, so typing stays fast. */
const PAGE = 200;

/** Where the tags opened in the tag tree are kept, on this device only. */
const EXPANDED_KEY = "notes.expandedTags";
/** Layouts that show one pane at a time, as the stylesheet's breakpoint has it. */
const SINGLE_PANE = "(width <= 1100px)";

function readExpanded(): Set<string> {
  try {
    const stored: unknown = JSON.parse(localStorage.getItem(EXPANDED_KEY) ?? "[]");
    return new Set(Array.isArray(stored) ? stored.filter((t): t is string => typeof t === "string") : []);
  } catch {
    return new Set();
  }
}

export type AppSetup = {
  session: Session;
  model: NotesModel;
  device: string;
  /** Suggest adding the app to the Home Screen (notes-spec §5.7). */
  homeScreenHint: boolean;
  dismissHomeScreenHint: () => void;
  settings: SettingsSetup;
  /** The attachments this device has (notes-spec §11). */
  files: AttachmentFiles;
  /** For notes of another account (notes-spec §5.6): sign in with that account. */
  signInAgain: () => void;
};

/**
 * The Notes app (notes-spec §9): three columns. The sidebar, under the
 * wordmark and New note, has Inbox, All notes and the tag tree; the list of
 * notes is headed by search; the open note starts with its text. Narrow
 * windows show the list or the note, one at a time, the note headed by the
 * way back; phones show the sidebar as Tags. Writer mode shows the open note
 * alone.
 */
export class NotesAppElement extends HTMLElement {
  private app!: AppSetup;
  private scope: Scope = "all";
  private query = "";
  private order: OrderChoice = "auto";
  private selected: string | null = null;
  /** What a narrow window shows; "tags" is the sidebar, which phones show on its own. Writer mode ("write") has every window. */
  private view: "list" | "note" | "tags" | "write" = "list";
  /** Tags whose children the tag tree shows. */
  private expanded = readExpanded();
  private limit = PAGE;
  private shown: string[] = [];
  /** Where in the list the selected note was last seen, so triage goes on from there once it leaves the Inbox. */
  private selectedAt = 0;
  private renderQueued = false;
  private homeScreenHint = false;
  private sync: SyncStatus = { state: "synced", pending: 0 };
  /** Whether the current history entry is a search being typed. */
  private searching = false;
  /** Whether the step back out of writer mode is under way, so a second Escape or tap does not take another. */
  private leaving = false;
  /** The tag being renamed, and the name typed for it so far. */
  private renaming: { from: string; to: string } | null = null;

  setup(app: AppSetup): void {
    this.app = app;
    this.homeScreenHint = app.homeScreenHint;
  }

  private dismissHomeScreenHint(): void {
    this.homeScreenHint = false;
    this.app.dismissHomeScreenHint();
    this.renderView();
  }

  connectedCallback(): void {
    this.classList.add("notes-app");
    const startNew = location.pathname === NEW_NOTE_PATH;
    // The address is written again in its own form, which the view may
    // correct: `/inbox?q=…` is a search of all notes, `/?q=…`.
    this.followAddress();
    this.write("replace");
    this.renderView();
    // The pane and the import dialog are in the page now.
    this.pane.setup(this.app.session, this.app.model, this.app.files);
    this.markScrolled(".list-pane", ".list-scroll");
    this.markScrolled(".note-section", ".note-section");
    this.importDialog.setup({
      session: this.app.session,
      model: this.app.model,
      device: this.app.device,
      edited: (noteIds) => void this.othersSaved(noteIds),
    });
    this.settingsDialog.setup(this.app.settings);
    this.renderView();
    // The manifest's New note shortcut (notes-spec §8).
    if (startNew) this.newNote("replace");
    this.app.model.subscribe(() => this.queueRender());
    this.addEventListener("open-tag", (e) => this.setScope(`tag:${(e as CustomEvent<string>).detail}`));
    this.addEventListener("leave-writing", () => this.leaveWriting());
    this.addEventListener("note-removed", () => this.noteRemoved());
    this.addEventListener("triaged", (e) => this.triaged((e as CustomEvent<{ skipped: boolean }>).detail.skipped));
    window.addEventListener("popstate", () => {
      const { view } = this;
      this.leaving = false;
      this.followAddress();
      this.renderView();
      if (view === "write" && this.view !== "write") this.leftWriting();
    });
    this.addEventListener("import-notes", () => this.importDialog.open());
    this.addEventListener("export-notes", () => void this.exportNotes());
    document.addEventListener("keydown", (e) => this.shortcut(e));
    // Saves are batched; these save at once (notes-spec §5.3).
    document.addEventListener("visibilitychange", () => {
      if (document.visibilityState === "hidden") void this.pane.flush();
      else void this.catchUp();
    });
    window.addEventListener("pagehide", () => void this.pane.flush());
    window.addEventListener("focus", () => void this.catchUp());
  }

  /** Shows where sync stands (notes-spec §5.6). */
  syncStatus(status: SyncStatus): void {
    this.sync = status;
    this.queueRender();
    void this.settingsDialog.refresh();
  }

  /** What the sync status line says; nothing while sync is fine. */
  private syncMessage(): TemplateResult | typeof nothing {
    const { state, pending, accounts } = this.sync;
    const waiting = pending === 0 ? "" : pending === 1 ? " 1 change waits to sync." : ` ${pending} changes wait to sync.`;
    switch (state) {
      case "synced":
        return nothing;
      case "offline":
        return html`Offline. Changes are saved on this device.${waiting}`;
      case "unreachable":
        return html`Can't reach the server. Changes are saved on this device.${waiting}`;
      case "signedOut":
        return html`<a href=${signInUrl}>Sign in to sync</a>. Changes are saved on this device.${waiting}`;
      case "otherAccount":
        return accounts
          ? html`The notes on this device belong to ${accounts.bound}, and you are signed in as ${accounts.signedIn}, so nothing is
              synced.
              <button type="button" @click=${() => this.app.signInAgain()}>Sign in as ${accounts.bound}</button>`
          : html`The notes on this device belong to another account, so nothing is synced.`;
      case "restored":
        return html`The server was restored from a backup. This device sends it its notes again at the next sync.${waiting}`;
    }
  }

  /** A sync saved these rows, pulled from the server. */
  async synced(rows: NoteRow[]): Promise<void> {
    this.app.model.apply(rows);
    if (this.pane.noteId && rows.some((r) => r.noteId === this.pane.noteId)) await this.pane.refresh();
  }

  /** Another tab saved these notes. */
  async othersSaved(noteIds: string[]): Promise<void> {
    await this.app.model.reloadRows(noteIds);
    if (this.pane.noteId && noteIds.includes(this.pane.noteId)) await this.pane.refresh();
  }

  /** Takes in what other tabs saved, in case their messages were missed. */
  private async catchUp(): Promise<void> {
    await this.app.model.reload();
    await this.pane.refresh();
  }

  private get pane(): NotePaneElement {
    return this.querySelector("a4-note-pane")!;
  }

  private get settingsDialog(): SettingsDialogElement {
    return this.querySelector("a4-settings-dialog")!;
  }

  private get shortcutsDialog(): ShortcutsDialogElement {
    return this.querySelector("a4-shortcuts-dialog")!;
  }

  private get importDialog(): ImportDialogElement {
    return this.querySelector("a4-import-dialog")!;
  }

  /** Downloads every note as Markdown, with its attachments, in a zip (notes-spec §10). */
  private async exportNotes(): Promise<void> {
    try {
      const { fileName, blob, missing } = await exportArchive([...this.app.model.rows()], this.app.session.now(), async (hash) => (await this.app.files.file(hash))?.bytes);
      download(fileName, blob);
      this.settingsDialog.exported({ missing });
    } catch (err) {
      this.settingsDialog.exported({ error: err instanceof Error ? err.message : String(err) });
    }
  }

  private get searchField(): HTMLInputElement {
    return this.querySelector<HTMLInputElement>(".search-field")!;
  }

  private queueRender(): void {
    if (this.renderQueued) return;
    this.renderQueued = true;
    queueMicrotask(() => {
      this.renderQueued = false;
      this.renderView();
    });
  }

  /** The view on screen, as its address names it (notes-spec §9). */
  private route(): Route {
    return { scope: this.scope, query: this.query, noteId: this.view === "note" || this.view === "write" ? this.selected : null, writing: this.view === "write" };
  }

  /** Shows the view the page's address names; another address shows All notes. */
  private followAddress(): void {
    const state = history.state as Partial<HistoryState> | null;
    const route = parseRoute(new URL(location.href), state) ?? { scope: "all", query: "", noteId: null, writing: false };
    // Searching from the Inbox covers all notes; in a tag or Trash, only those (notes-spec §6).
    this.scope = route.query.trim() !== "" && route.scope === "inbox" ? "all" : route.scope;
    this.query = route.query;
    if (route.noteId !== null) this.selected = route.noteId;
    this.view = route.noteId === null ? "list" : route.writing ? "write" : "note";
    this.limit = PAGE;
    this.searching = false;
  }

  /** Records the view on screen in history: as a new entry, or in place of the current one. */
  private write(how: "push" | "replace"): void {
    const depth = (history.state as Partial<HistoryState> | null)?.depth ?? 0;
    const state: HistoryState = { scope: this.scope, depth: how === "push" ? depth + 1 : depth };
    const address = routeAddress(this.route());
    if (how === "push") history.pushState(state, "", address);
    else history.replaceState(state, "", address);
  }

  /** Goes to another view, as a new history entry. */
  private navigate(): void {
    this.searching = false;
    this.write("push");
    this.renderView();
  }

  private setScope(scope: Scope): void {
    this.scope = scope;
    if (scope === "inbox") this.query = "";
    this.limit = PAGE;
    this.view = "list";
    this.navigate();
    this.querySelector(".list-scroll")?.scrollTo({ top: 0 });
    // The Inbox is for sorting: it opens at its oldest note, which a single
    // pane shows at once, with the list one step back (notes-spec §9).
    if (scope === "inbox" && this.shown.length > 0) this.select(this.shown[0], matchMedia(SINGLE_PANE).matches);
  }

  /** A triage action is done: the next note of the Inbox, or the one after a skipped one. */
  private triaged(skipped: boolean): void {
    if (this.scope !== "inbox") return;
    const at = this.selected === null ? -1 : this.shown.indexOf(this.selected);
    // A sorted note has left the list, and the next one has taken its place.
    const next = at === -1 ? this.selectedAt : skipped ? at + 1 : at;
    const id = this.shown[Math.min(next, this.shown.length - 1)];
    if (id === undefined) {
      this.selected = null;
    } else if (id !== this.selected) {
      this.selected = id;
    } else {
      return;
    }
    this.write("replace");
    this.renderView();
    if (id) this.querySelector(`[data-note-id="${CSS.escape(id)}"]`)?.scrollIntoView({ block: "nearest" });
  }

  /** A search is one history entry: its first keystroke adds it, the rest replace it. */
  private search(query: string): void {
    this.query = query;
    // Searching covers all notes, or the open tag or Trash; the Inbox is for sorting (notes-spec §6).
    if (query.trim() !== "" && this.scope === "inbox") this.scope = "all";
    this.limit = PAGE;
    this.view = "list";
    this.write(this.searching ? "replace" : "push");
    this.searching = true;
    this.renderView();
    this.querySelector(".list-scroll")?.scrollTo({ top: 0 });
  }

  /** The collection a search stays in, as the search box names it: a tag or Trash; null for all notes. */
  private within(): string | null {
    const tag = scopeTag(this.scope);
    return tag !== null ? `#${tag}` : this.scope === "trash" ? "Trash" : null;
  }

  /**
   * Search heads the list (notes-spec §9): where a narrow window shows the
   * note or the tags, the list comes back first, as a step Back undoes.
   */
  private focusSearch(): void {
    if (this.view !== "list") {
      this.view = "list";
      this.navigate();
    }
    this.searchField.focus();
    this.searchField.select();
  }

  /** Searches all notes rather than the open tag or Trash. */
  private searchEverywhere(): void {
    this.scope = "all";
    this.limit = PAGE;
    this.view = "list";
    this.navigate();
    this.searchField.focus();
  }

  /** On phones: the sidebar, with the tag tree, on its own. */
  private showTags(): void {
    this.view = "tags";
    this.renderView();
  }

  private toggleTag(path: string): void {
    if (this.expanded.has(path)) this.expanded.delete(path);
    else this.expanded.add(path);
    this.saveExpanded();
    this.renderView();
  }

  private saveExpanded(): void {
    try {
      localStorage.setItem(EXPANDED_KEY, JSON.stringify([...this.expanded]));
    } catch {
      // Not kept; the tree still opens for now.
    }
  }

  /** The notes renaming a tag changes: those that carry it or a tag below it, in Trash too. */
  private renamed(from: string): NoteRow[] {
    return [...this.app.model.rows()].filter((r) => r.metadata !== null && !r.purged && hasTag(r, from));
  }

  private startRename(from: string): void {
    this.renaming = { from, to: from };
    this.renderView();
    const field = this.querySelector<HTMLInputElement>(".tag-rename input")!;
    field.focus();
    field.select();
  }

  private endRename(): void {
    this.renaming = null;
    this.renderView();
    this.querySelector<HTMLButtonElement>(".rename-tag")?.focus();
  }

  /**
   * Renames or moves the open tag (notes-spec §4.2): the token is written
   * again in every note that carries it or a tag below it, in one save, and
   * the view goes on to the tag under its new name.
   */
  private async submitRename(e: SubmitEvent): Promise<void> {
    e.preventDefault();
    if (this.renaming === null) return;
    const field = (e.target as HTMLFormElement).elements.namedItem("tag") as HTMLInputElement;
    const { from } = this.renaming;
    const to = cleanTag(field.value);
    if (to === null) {
      field.setCustomValidity("A tag starts with a letter, then letters, digits, -, _ or /.");
      field.reportValidity();
      return;
    }
    if (to !== from) {
      const noteIds = this.renamed(from).map((r) => r.noteId);
      await this.app.session.editNotes(noteIds, (text) => ({ edits: renameTagEdits(text, from, to), attachments: [] }));
      await this.othersSaved(noteIds);
      // Open tags stay open under their new names.
      for (const path of [...this.expanded]) {
        const moved = renamedTag(path, from, to);
        if (moved !== null) {
          this.expanded.delete(path);
          this.expanded.add(moved);
        }
      }
      this.saveExpanded();
      // The old name's view is gone; its history entry shows the new one.
      this.scope = `tag:${to}`;
      this.write("replace");
    }
    this.endRename();
  }

  /** What a rename will change, as the new name is typed. */
  private renamePreview(from: string, to: string): string {
    const clean = cleanTag(to);
    if (clean === null || clean === from) return "";
    const rows = this.renamed(from);
    const trashed = rows.filter((r) => r.trashed).length;
    let text = `Changes ${rows.length} ${rows.length === 1 ? "note" : "notes"}`;
    if (trashed > 0) text += `, ${trashed} of them in Trash`;
    text += ".";
    const exists = [...this.app.model.rows()].some(
      (r) => r.metadata !== null && !r.purged && r.tags.some((t) => (t === clean || t.startsWith(`${clean}/`)) && renamedTag(t, from, clean) === null),
    );
    if (exists) text += ` #${clean} exists already: these notes join it.`;
    return text;
  }

  private renameForm(from: string, to: string): TemplateResult {
    return html`<form
      class="tag-rename"
      @submit=${(e: SubmitEvent) => void this.submitRename(e)}
      @keydown=${(e: KeyboardEvent) => {
        if (e.key === "Escape" && !isInputMethodKey(e)) {
          e.preventDefault();
          this.endRename();
        }
      }}
    >
      <label for="tag-rename-name">New name, with / to place it under another tag</label>
      <input
        id="tag-rename-name"
        name="tag"
        autocomplete="off"
        autocapitalize="none"
        aria-describedby="tag-rename-preview"
        .value=${to}
        @input=${(e: Event) => {
          const field = e.target as HTMLInputElement;
          field.setCustomValidity("");
          this.renaming = { from, to: field.value };
          this.renderView();
        }}
      />
      <button type="submit">Rename</button>
      <button type="button" @click=${() => this.endRename()}>Cancel</button>
      <p id="tag-rename-preview" class="rename-preview" aria-live="polite">${this.renamePreview(from, to)}</p>
    </form>`;
  }

  /** The way back from a note on narrow layouts: a step back, if there is one. */
  /**
   * Marks a column while it is scrolled, so the controls it keeps in place
   * show an edge over what scrolls under them.
   */
  private markScrolled(column: string, scroller: string): void {
    const element = this.querySelector<HTMLElement>(column)!;
    const scrolling = element.matches(scroller) ? element : element.querySelector<HTMLElement>(scroller)!;
    scrolling.addEventListener("scroll", () => element.toggleAttribute("data-scrolled", scrolling.scrollTop > 0), { passive: true });
  }

  private backToList(): void {
    if (((history.state as Partial<HistoryState> | null)?.depth ?? 0) > 0) {
      history.back();
      return;
    }
    this.view = "list";
    this.write("replace");
    this.renderView();
  }

  /** Whether a note is open, so that it can be written in writer mode. */
  private canWrite(): boolean {
    if (this.selected === null) return false;
    const row = this.app.model.row(this.selected);
    // A new note has no row until it has text.
    return row ? !row.purged : this.querySelector<NotePaneElement>("a4-note-pane")?.noteId === this.selected;
  }

  /** Opens writer mode (notes-spec §9), on a new note when none is open, as a step Back undoes. */
  private startWriting(): void {
    if (!this.canWrite()) this.newNote();
    this.view = "write";
    // The editor takes the focus in this same tap, or a phone opens no keyboard.
    this.navigate();
  }

  /** Leaves writer mode, for the view it was opened from. */
  private leaveWriting(): void {
    if (this.leaving) return;
    if (((history.state as Partial<HistoryState> | null)?.depth ?? 0) > 0) {
      this.leaving = true;
      history.back();
      return;
    }
    this.view = "note";
    this.write("replace");
    this.renderView();
    this.leftWriting();
  }

  /** The control that left writer mode is gone: the focus goes to the one that opens it, unless the note has it. */
  private leftWriting(): void {
    if (!this.pane.editing) this.querySelector<HTMLButtonElement>(".write")?.focus();
  }

  /** The note shown was removed from all devices here: its list shows, in place of it. */
  private noteRemoved(): void {
    this.selected = null;
    this.view = "list";
    this.write("replace");
    this.renderView();
  }

  /** Selects a note; opening it is a new history entry, moving to it replaces the current one. */
  private select(noteId: string, open: boolean): void {
    this.selected = noteId;
    if (open) {
      this.view = "note";
      this.navigate();
    } else {
      this.searching = false;
      this.write("replace");
      this.renderView();
    }
    this.querySelector(`[data-note-id="${CSS.escape(noteId)}"]`)?.scrollIntoView({ block: "nearest" });
  }

  private move(by: number): void {
    if (this.shown.length === 0) return;
    const at = this.selected ? this.shown.indexOf(this.selected) : -1;
    const next = at === -1 ? 0 : Math.max(0, Math.min(this.shown.length - 1, at + by));
    this.select(this.shown[next], false);
  }

  /** Opens a new note in the note pane (notes-spec §8). */
  private newNote(how: "push" | "replace" = "push"): void {
    // notes-spec §4.3: where the note was started.
    const context = this.scope === "trash" ? "all" : this.query.trim() !== "" && scopeTag(this.scope) === null ? "search" : this.scope;
    const { device } = this.app;
    // On narrow layouts the note pane must show before the editor takes the
    // focus, in this same tap, or a phone opens no keyboard.
    this.view = "note";
    this.querySelector<HTMLElement>(".panes")!.dataset.view = "note";
    this.selected = this.pane.startNew((now) => captureMetadata({ now, device, context }));
    this.searching = false;
    this.write(how);
    this.renderView();
  }

  private shortcut(e: KeyboardEvent): void {
    if (e.defaultPrevented || isInputMethodKey(e)) return;
    const target = e.target as HTMLElement;
    // A dialog's keys are its own.
    if (target.closest("dialog")) return;
    if (e.key === "Enter" && (e.ctrlKey || e.metaKey) && e.shiftKey && !e.altKey) {
      e.preventDefault();
      if (this.view === "write") this.leaveWriting();
      else this.startWriting();
      return;
    }
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    if (this.view === "write") {
      // The other keys act on the list and the Inbox, which do not show.
      if (e.key === "Escape") {
        e.preventDefault();
        this.leaveWriting();
      }
      return;
    }
    const typing = target.closest("input, textarea, select, [contenteditable]") !== null;
    if (typing) {
      if (target === this.searchField) this.searchKey(e);
      return;
    }
    if (e.key === "/") {
      e.preventDefault();
      this.focusSearch();
    } else if (e.key === "n") {
      e.preventDefault();
      this.newNote();
    } else if (e.key === "w") {
      e.preventDefault();
      this.startWriting();
    } else if (e.key === "?") {
      e.preventDefault();
      this.shortcutsDialog.toggle();
    } else if (e.key === "j") {
      this.move(1);
    } else if (e.key === "k") {
      this.move(-1);
    } else if (this.pane.triageKey(e.key)) {
      e.preventDefault();
    } else if (e.key === "Enter" && this.selected && target.closest("button, a") === null) {
      e.preventDefault();
      this.select(this.selected, true);
      this.pane.focusEditor();
    }
  }

  private searchKey(e: KeyboardEvent): void {
    if (e.key === "Escape") {
      this.search("");
      this.searchField.blur();
    } else if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      this.move(e.key === "ArrowDown" ? 1 : -1);
    } else if (e.key === "Enter") {
      e.preventDefault();
      const id = this.selected && this.shown.includes(this.selected) ? this.selected : this.shown[0];
      if (!id) return;
      this.select(id, true);
      this.pane.focusEditor();
    }
  }

  private effectiveOrder(hasTerms: boolean): Order {
    if (this.order !== "auto") return this.order;
    if (hasTerms) return "relevance";
    // The Inbox is worked oldest first (notes-spec §9).
    return this.scope === "inbox" ? "oldest" : "newest";
  }

  private renderView(): void {
    if (!this.app) return;
    const { model } = this.app;
    const q = parseQuery(this.query);
    const order = this.effectiveOrder(q.terms.length > 0);
    const tag = scopeTag(this.scope);
    const within = this.within();
    // A rename belongs to its tag's view; going elsewhere drops it.
    if (this.renaming !== null && this.renaming.from !== tag) this.renaming = null;
    let listed = listNotes(model.rows(), model.index, q, { order, trash: this.scope === "trash", now: Date.now(), opened: model.opened() });
    if (this.scope === "inbox") listed = listed.filter((l) => inInbox(l.row));
    if (tag !== null) listed = listed.filter((l) => hasTag(l.row, tag));
    this.shown = listed.map((l) => l.row.noteId);
    const selectedAt = this.selected === null ? -1 : this.shown.indexOf(this.selected);
    if (selectedAt !== -1) this.selectedAt = selectedAt;
    let inboxCount = 0;
    let trashCount = 0;
    for (const r of model.rows()) {
      if (inInbox(r)) inboxCount++;
      if (r.metadata !== null && r.trashed) trashCount++;
    }
    const scopeLabel = within ?? (this.scope === "inbox" ? "Inbox" : "All notes");
    const tree = tagTree(model.rows());
    const route = this.route();
    document.title = routeTitle(route, route.noteId !== null ? model.row(route.noteId)?.title || undefined : undefined);

    render(
      html`
        ${this.homeScreenHint
          ? html`<aside class="home-screen-hint" aria-label="Keep your notes on this device">
              <p>
                Safari may clear notes kept in a browser tab after a week without a visit. Add Notes to your Home Screen to
                keep them: tap <strong>Share</strong>, then <strong>Add to Home Screen</strong>.
              </p>
              <button type="button" @click=${() => this.dismissHomeScreenHint()}>Dismiss</button>
            </aside>`
          : nothing}
        <p class="sync-status" role="status">${this.syncMessage()}</p>
        <main class="panes" data-view=${this.view}>
          <div class="sidebar">
            <div class="side-head column-head">
              <h1 class="wordmark"><span>Notes</span></h1>
              <button type="button" class="primary new-note" aria-keyshortcuts="n" @click=${() => this.newNote()}>New note <kbd>n</kbd></button>
            </div>
            <nav class="sidebar-nav" aria-label="Notes">
              <ul class="collections">
                ${this.collection("inbox", "Inbox", inboxCount)} ${this.collection("all", "All notes", this.countAll())}
              </ul>
              ${tree.length > 0
                ? html`<section class="tag-tree" aria-labelledby="tag-tree-head">
                    <h2 id="tag-tree-head">Tags</h2>
                    ${this.tagList(tree, tag === null ? new Set() : new Set(ancestors(tag)))}
                  </section>`
                : nothing}
              <ul class="collections trash-collection">
                ${this.collection("trash", "Trash", trashCount)}
              </ul>
              <div class="sidebar-tools">
                <button type="button" @click=${() => void this.settingsDialog.open()}>Settings</button>
                <button type="button" class="shortcuts-button" aria-keyshortcuts="?" @click=${() => this.shortcutsDialog.toggle()}>
                  Keyboard shortcuts <kbd>?</kbd>
                </button>
              </div>
            </nav>
          </div>
          <section class="list-pane" aria-label=${scopeLabel}>
            <form class="search column-head" role="search" @submit=${(e: Event) => e.preventDefault()}>
              ${within !== null
                ? html`<button type="button" class="scope-chip" aria-label=${`Search all notes, not only ${within}`} @click=${() => this.searchEverywhere()}>
                    in ${within} <span aria-hidden="true">×</span>
                  </button>`
                : nothing}
              <input
                class="search-field"
                type="search"
                placeholder=${within !== null ? `Search ${within}` : "Search notes"}
                aria-label=${within !== null ? `Search ${within}` : "Search notes"}
                aria-keyshortcuts="/"
                autocomplete="off"
                .value=${this.query}
                @input=${(e: Event) => this.search((e.target as HTMLInputElement).value)}
              />
            </form>
            <div class="list-head">
              ${tag !== null && ancestors(tag).length > 0
                ? html`<nav class="tag-path" aria-label="Tags above">
                    <ol>
                      ${ancestors(tag).map(
                        (a) => html`<li>
                          <button type="button" class="tag-up" title=${`#${a}`} @click=${() => this.setScope(`tag:${a}`)}>#${a.slice(a.lastIndexOf("/") + 1)}</button>
                        </li>`,
                      )}
                    </ol>
                  </nav>`
                : nothing}
              <h2>${tag !== null ? `#${tag.slice(tag.lastIndexOf("/") + 1)}` : scopeLabel}</h2>
            </div>
            <div class="list-tools">
              <span class="list-count">${listed.length} ${listed.length === 1 ? "note" : "notes"}</span>
              ${tag !== null && this.renaming?.from !== tag
                ? html`<button type="button" class="rename-tag" aria-label=${`Rename #${tag}`} @click=${() => this.startRename(tag)}>Rename…</button>`
                : nothing}
              <select aria-label="Order" .value=${this.order} @change=${(e: Event) => this.changeOrder(e)}>
                <option value="auto">${q.terms.length > 0 ? "Best match" : this.scope === "inbox" ? "Oldest first" : "Newest first"} (default)</option>
                <option value="relevance">Best match</option>
                <option value="newest">Newest first</option>
                <option value="oldest">Oldest first</option>
                <option value="edited">Recently edited</option>
              </select>
            </div>
            ${tag !== null && this.renaming?.from === tag ? this.renameForm(tag, this.renaming.to) : nothing}
            <div class="list-scroll">${this.list(listed, order, q.terms)}</div>
          </section>
          <section class="note-section" aria-label="Open note">
            <div class="note-head column-head">
              <button type="button" class="back" @click=${() => this.backToList()}>← Notes</button>
              <button type="button" class="write" aria-keyshortcuts="w" title="Write (w)" ?hidden=${!this.canWrite()} @click=${() => this.startWriting()}>
                <svg class="write-icon" viewBox="0 0 20 20" aria-hidden="true"><path d="M3 7V3h4M13 3h4v4M17 13v4h-4M7 17H3v-4M6.5 10h7" /></svg>
                <span class="write-label">Write</span>
              </button>
            </div>
            <a4-note-pane></a4-note-pane>
          </section>
        </main>
        <nav class="bottombar" aria-label="Sections">
          <button type="button" aria-current=${this.scope === "all" && this.view === "list" ? "page" : "false"} @click=${() => this.setScope("all")}>
            Notes
          </button>
          <button type="button" aria-current=${this.view === "tags" || (tag !== null && this.view === "list") ? "page" : "false"} @click=${() => this.showTags()}>
            Tags
          </button>
          <button type="button" aria-current=${this.scope === "inbox" && this.view === "list" ? "page" : "false"} @click=${() => this.setScope("inbox")}>
            Inbox <span class="badge">${inboxCount}</span>
          </button>
          <button type="button" class="primary new-note-button" @click=${() => this.newNote()}>New note</button>
        </nav>
        <a4-import-dialog></a4-import-dialog>
        <a4-settings-dialog></a4-settings-dialog>
        <a4-shortcuts-dialog></a4-shortcuts-dialog>
      `,
      this,
    );
    this.pane.triage = this.scope === "inbox";
    void this.pane.show(this.selected, q.terms);
    this.pane.writing = this.view === "write";
  }

  private countAll(): number {
    let n = 0;
    for (const r of this.app.model.rows()) if (r.metadata !== null && !r.trashed) n++;
    return n;
  }

  private changeOrder(e: Event): void {
    this.order = (e.target as HTMLSelectElement).value as OrderChoice;
    this.renderView();
  }

  /** A level of the tag tree; `open` holds the tags above the open one, which show their children. */
  private tagList(nodes: TagNode[], open: Set<string>): TemplateResult {
    return html`<ul class="tags">
      ${nodes.map((n) => {
        const expanded = n.children.length > 0 && (this.expanded.has(n.path) || open.has(n.path));
        return html`<li>
          <div class="tag-row">
            ${n.children.length > 0
              ? html`<button
                  type="button"
                  class="tag-toggle"
                  aria-expanded=${expanded ? "true" : "false"}
                  aria-label=${`Tags under #${n.path}`}
                  @click=${() => this.toggleTag(n.path)}
                ></button>`
              : nothing}
            <button
              type="button"
              class="tag-item"
              aria-current=${this.scope === `tag:${n.path}` ? "page" : "false"}
              @click=${() => this.setScope(`tag:${n.path}`)}
            >
              <span class="tag-name" title=${`#${n.path}`}>#${n.name}</span><span class="count">${n.count}</span>
            </button>
          </div>
          ${expanded ? this.tagList(n.children, open) : nothing}
        </li>`;
      })}
    </ul>`;
  }

  private collection(scope: Scope, label: string, count: number): TemplateResult {
    return html`<li>
      <button type="button" class="collection" aria-current=${this.scope === scope ? "page" : "false"} @click=${() => this.setScope(scope)}>
        <span>${label}</span><span class="count">${count}</span>
      </button>
    </li>`;
  }

  private list(listed: Listed[], order: Order, terms: string[]): TemplateResult {
    if (listed.length === 0) {
      const within = this.within();
      if (this.query.trim() !== "" && within !== null) {
        return html`<p class="list-empty">
          No notes in ${within} match.
          <button type="button" @click=${() => this.searchEverywhere()}>Search all notes</button>
        </p>`;
      }
      const empty =
        this.query.trim() !== ""
          ? "No notes match."
          : this.scope === "inbox"
            ? "The Inbox is empty."
            : this.scope === "trash"
              ? "Trash is empty."
              : scopeTag(this.scope) !== null
                ? `No notes are tagged #${scopeTag(this.scope)}.`
                : "No notes yet. Press New note to write one.";
      return html`<p class="list-empty">${empty}</p>`;
    }
    const page = listed.slice(0, this.limit);
    const more =
      listed.length > page.length
        ? html`<button type="button" class="show-more" @click=${() => this.showMore()}>Show ${Math.min(PAGE, listed.length - page.length)} more</button>`
        : nothing;
    if (order !== "newest" && order !== "oldest") {
      return html`<ol class="note-list">${page.map((l) => this.card(l.row, terms, false))}</ol>${more}`;
    }
    // Grouped by month and day of the note date, in the zone it was captured in.
    const months: { label: string; days: { label: string; rows: NoteRow[] }[] }[] = [];
    let lastMonth = "";
    let lastDay = "";
    for (const { row } of page) {
      const date = noteDate(row);
      const day = dayOf(date);
      if (day.slice(0, 7) !== lastMonth) {
        lastMonth = day.slice(0, 7);
        months.push({ label: monthLabel(date), days: [] });
        lastDay = "";
      }
      const days = months[months.length - 1].days;
      if (day !== lastDay) {
        lastDay = day;
        days.push({ label: dayLabel(date), rows: [] });
      }
      days[days.length - 1].rows.push(row);
    }
    return html`${months.map(
        (m) => html`<section class="month" aria-label=${m.label}>
          <h3 class="month-head">${m.label}</h3>
          ${m.days.map(
            (d) => html`<h4 class="day-head">${d.label}</h4>
              <ol class="note-list">${d.rows.map((r) => this.card(r, terms, true))}</ol>`,
          )}
        </section>`,
      )}${more}`;
  }

  private showMore(): void {
    this.limit += PAGE;
    this.renderView();
  }

  private card(row: NoteRow, terms: string[], timeOnly: boolean): TemplateResult {
    const date = noteDate(row);
    const text = snippet(row.text, terms);
    return html`<li>
      <button
        type="button"
        class="note-card"
        data-note-id=${row.noteId}
        aria-current=${this.selected === row.noteId ? "true" : "false"}
        @click=${() => this.select(row.noteId, true)}
      >
        <span class="card-title">${highlight(row.title || "Untitled", terms)}</span>
        <time class="card-date" datetime=${date}>${timeOnly ? timeLabel(date) : dateLabel(date)}</time>
        ${text ? html`<span class="card-snippet">${highlight(text, terms)}</span>` : nothing}
        ${row.tags.length > 0 ? html`<span class="card-tags">${row.tags.map((t) => html`<span class="tag" title=${`#${t}`}>#${t}</span>`)}</span>` : nothing}
      </button>
    </li>`;
  }
}

/** Text with the words matching the search marked. */
function highlight(text: string, terms: string[]): TemplateResult | string {
  const ranges = matchRanges(text, terms);
  if (ranges.length === 0) return text;
  const parts: (string | TemplateResult)[] = [];
  let at = 0;
  for (const [from, to] of ranges) {
    parts.push(text.slice(at, from), html`<mark>${text.slice(from, to)}</mark>`);
    at = to;
  }
  parts.push(text.slice(at));
  return html`${parts}`;
}

customElements.define("a4-notes-app", NotesAppElement);
