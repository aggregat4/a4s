import { html, nothing, render, type TemplateResult } from "lit";
import type { NotesModel } from "../../app/notes-model.js";
import type { Session } from "../../app/session.js";
import { importedBefore, importNotes, pickedFiles, readVault, type ReadVault } from "../../app/vault.js";
import {
  DEFAULT_INBOX_FOLDER,
  planImport,
  type FieldChoice,
  type ImportOptions,
  type ImportPlan,
  type ImportReport,
} from "../../domain/obsidian-import.js";

export type ImportSetup = {
  session: Session;
  model: NotesModel;
  device: string;
  /** Called with notes the import edited, which may be open. */
  edited: (noteIds: string[]) => void;
};

type Step =
  | { name: "choose"; error: string }
  | { name: "reading" }
  | { name: "report"; read: ReadVault; plan: ImportPlan }
  | { name: "running"; plan: ImportPlan; done: number; stopping: boolean }
  | { name: "finished"; plan: ImportPlan; done: number; error: string };

const CHOICES: { value: FieldChoice; label: string }[] = [
  { value: "createdAt", label: "Use as creation date" },
  { value: "title", label: "Use as title" },
  { value: "tags", label: "Use as tags" },
  { value: "text", label: "Keep as text" },
  { value: "drop", label: "Drop" },
];

const DATE_SOURCES = { frontMatter: "front matter", fileName: "the file name", fileTime: "the file's modification time" } as const;

/**
 * The Obsidian import (notes-spec §10): pick a vault folder, check the
 * pre-import report and make its choices, then import. Nothing is written
 * before the import is confirmed, so the report is also the dry run.
 */
export class ImportDialogElement extends HTMLElement {
  private app!: ImportSetup;
  private step: Step = { name: "choose", error: "" };
  private inboxFolder = DEFAULT_INBOX_FOLDER;
  private excluded = new Set<string>();
  private fields: Record<string, FieldChoice> = {};
  private readonly timeZone = Intl.DateTimeFormat().resolvedOptions().timeZone;

  setup(app: ImportSetup): void {
    this.app = app;
    this.renderView();
  }

  private get dialog(): HTMLDialogElement {
    return this.querySelector("dialog")!;
  }

  open(): void {
    if (this.dialog.open) return;
    if (this.step.name !== "running") this.step = { name: "choose", error: "" };
    this.renderView();
    this.dialog.showModal();
  }

  private close(): void {
    // A running import keeps going; it can be stopped from the dialog.
    if (this.step.name !== "running") this.step = { name: "choose", error: "" };
    this.dialog.close();
  }

  private async chosen(input: HTMLInputElement): Promise<void> {
    const files = pickedFiles(input.files ?? []);
    input.value = "";
    if (files.length === 0) return;
    this.step = { name: "reading" };
    this.excluded = new Set();
    this.fields = {};
    this.renderView();
    try {
      const read = await readVault(files);
      if (read.vault.notes.length === 0) {
        this.step = { name: "choose", error: "That folder has no Markdown files." };
      } else {
        this.step = { name: "report", read, plan: this.plan(read) };
      }
    } catch (err) {
      this.step = { name: "choose", error: `The folder could not be read: ${String(err)}` };
    }
    this.renderView();
  }

  private plan(read: ReadVault): ImportPlan {
    const options: ImportOptions = { inboxFolder: this.inboxFolder.trim(), excludedFolders: this.excluded, fields: this.fields, timeZone: this.timeZone };
    return planImport(read.vault, options, importedBefore(this.app.model.rows()));
  }

  /** Plans again after a choice in the report changed. */
  private replan(): void {
    if (this.step.name !== "report") return;
    this.step = { ...this.step, plan: this.plan(this.step.read) };
    this.renderView();
  }

  private setExcluded(folder: string, excluded: boolean): void {
    if (excluded) this.excluded.add(folder);
    else this.excluded.delete(folder);
    this.replan();
  }

  private async run(read: ReadVault, plan: ImportPlan): Promise<void> {
    const running = { name: "running" as const, plan, done: 0, stopping: false };
    this.step = running;
    this.renderView();
    let error = "";
    try {
      await importNotes(this.app.session, read, plan, {
        device: this.app.device,
        timeZone: this.timeZone,
        stopped: () => running.stopping,
        progress: (done) => {
          running.done = done;
          this.renderView();
        },
      });
    } catch (err) {
      error = err instanceof Error ? err.message : String(err);
    }
    const converted = running.done - plan.notes.length;
    if (converted > 0) this.app.edited(plan.conversions.slice(0, converted).map((c) => c.noteId));
    this.step = { name: "finished", plan, done: running.done, error };
    if (!this.dialog.open) this.dialog.showModal();
    this.renderView();
  }

  private stop(): void {
    if (this.step.name !== "running") return;
    this.step.stopping = true;
    this.renderView();
  }

  private renderView(): void {
    render(
      html`<dialog class="dialog import-dialog" aria-labelledby="import-title" @cancel=${(e: Event) => this.cancel(e)}>
        <h2 id="import-title">Import from Obsidian</h2>
        ${this.body()}
      </dialog>`,
      this,
    );
  }

  private cancel(e: Event): void {
    e.preventDefault();
    this.close();
  }

  private body(): TemplateResult {
    const step = this.step;
    switch (step.name) {
      case "choose":
        return html`<p>
            Choose your vault's folder. Its notes are read on this device, and a report shows what will be imported before
            anything is saved. Importing again later skips the notes imported already.
          </p>
          ${step.error ? html`<p class="import-error" role="alert">${step.error}</p>` : nothing}
          <div class="dialog-actions">
            <button type="button" @click=${() => this.close()}>Cancel</button>
            <button type="button" class="primary" @click=${() => this.querySelector<HTMLInputElement>(".vault-picker")!.click()}>
              Choose vault folder…
            </button>
            <input
              type="file"
              class="vault-picker"
              aria-label="Vault folder"
              hidden
              webkitdirectory
              multiple
              @change=${(e: Event) => void this.chosen(e.target as HTMLInputElement)}
            />
          </div>`;
      case "reading":
        return html`<p role="status">Reading the vault…</p>`;
      case "report":
        return this.report(step.read, step.plan);
      case "running":
        return html`<p role="status">${step.stopping ? "Stopping…" : progress(step.plan, step.done)}</p>
          <progress max=${total(step.plan)} .value=${step.done}></progress>
          <div class="dialog-actions">
            <button type="button" ?disabled=${step.stopping} @click=${() => this.stop()}>Stop</button>
          </div>`;
      case "finished":
        return html`<p role="status">
            ${progress(step.plan, step.done)}
            ${step.done < total(step.plan) ? "Import again to bring in the rest; the notes imported now are skipped." : nothing}
          </p>
          ${step.error ? html`<p class="import-error" role="alert">The import stopped: ${step.error}</p>` : nothing}
          <div class="dialog-actions">
            <button type="button" class="primary" @click=${() => this.close()}>Close</button>
          </div>`;
    }
  }

  private report(read: ReadVault, plan: ImportPlan): TemplateResult {
    const r = plan.report;
    const n = plan.notes.length;
    const k = plan.conversions.length;
    return html`<p class="import-summary">
        ${count(n, "note")} to import.
        ${r.alreadyImported > 0 ? html`${r.alreadyImported} imported before and skipped.` : nothing}
        ${k > 0 ? html`${count(k, "note")} imported before ${k === 1 ? "gets its" : "get their"} embedded files as attachments.` : nothing}
      </p>
      ${r.changedSinceImport.length > 0
        ? html`<section class="import-section">
            <h3>Changed since they were imported</h3>
            <p>These files were imported before and have changed in Obsidian since. They are skipped, not overwritten.</p>
            ${paths(r.changedSinceImport)}
          </section>`
        : nothing}
      ${this.folders(r)} ${this.fieldsSection(r)}
      <section class="import-section">
        <h3>Tags</h3>
        <p>Tags found in the notes. A false one, such as a colour or a CSS selector, is best fixed in the vault first.</p>
        ${r.tags.length === 0
          ? html`<p>None.</p>`
          : html`<ul class="import-tags">
              ${r.tags.map((t) => html`<li>#${t.tag} <span class="count">${t.notes}</span></li>`)}
            </ul>`}
      </section>
      <section class="import-section">
        <h3>Creation dates</h3>
        <ul>
          ${(Object.keys(DATE_SOURCES) as (keyof typeof DATE_SOURCES)[]).map(
            (k) => html`<li>${r.dates[k]} from ${DATE_SOURCES[k]}</li>`,
          )}
        </ul>
      </section>
      <section class="import-section">
        <h3>Links and embeds</h3>
        <p>${r.wikilinks} wikilinks in ${r.notesWithWikilinks} notes stay as text.</p>
        ${this.embeds(r)}
      </section>
      ${r.emptyNotes.length > 0 || r.largeNotes.length > 0
        ? html`<section class="import-section">
            <h3>Other content</h3>
            ${r.emptyNotes.length > 0 ? html`<p>Empty notes, imported with their title:</p>${paths(r.emptyNotes)}` : nothing}
            ${r.largeNotes.length > 0 ? html`<p>Notes larger than 256 KB, which are slow to edit:</p>${paths(r.largeNotes)}` : nothing}
          </section>`
        : nothing}
      <div class="dialog-actions">
        <button type="button" @click=${() => this.close()}>Cancel</button>
        <button type="button" class="primary" ?disabled=${n + k === 0} @click=${() => void this.run(read, plan)}>
          ${k === 0 ? `Import ${count(n, "note")}` : n === 0 ? `Update ${count(k, "note")}` : `Import ${count(n, "note")} and update ${k}`}
        </button>
      </div>`;
  }

  private embeds(r: ImportReport): TemplateResult {
    const { images, others, bytes } = r.attachments;
    return html`<p>
        ${count(r.embeds, "embed")}.
        ${images + others > 0
          ? html`${count(images, "image")} and ${count(others, "other file")} become attachments, ${size(bytes)} in all.`
          : nothing}
        ${r.embeddedNotes > 0 ? html`${count(r.embeddedNotes, "embedded note")} ${r.embeddedNotes === 1 ? "stays" : "stay"} as text.` : nothing}
      </p>
      ${r.unresolvedEmbeds.length > 0 ? html`<p>Not in the vault, so they stay as text:</p>${paths(r.unresolvedEmbeds)}` : nothing}
      ${r.tooLargeEmbeds.length > 0 ? html`<p>Larger than 16 MB, so they stay as text:</p>${paths(r.tooLargeEmbeds)}` : nothing}`;
  }

  private folders(r: ImportReport): TemplateResult {
    const excludedAbove = (folder: string) => [...this.excluded].some((f) => folder !== f && folder.startsWith(`${f}/`));
    return html`<section class="import-section">
      <h3>Folders</h3>
      <label class="import-inbox">
        Inbox folder, whose notes get no tag
        <input
          type="text"
          .value=${this.inboxFolder}
          @change=${(e: Event) => {
            this.inboxFolder = (e.target as HTMLInputElement).value;
            this.replan();
          }}
        />
      </label>
      <table>
        <thead>
          <tr>
            <th scope="col">Import</th>
            <th scope="col">Folder</th>
            <th scope="col">Files</th>
            <th scope="col">Tag</th>
          </tr>
        </thead>
        <tbody>
          ${r.folders.map(
            (f) => html`<tr>
              <td>
                <input
                  type="checkbox"
                  aria-label=${`Import ${f.folder || "the vault's top folder"}`}
                  .checked=${!f.excluded}
                  ?disabled=${excludedAbove(f.folder)}
                  @change=${(e: Event) => this.setExcluded(f.folder, !(e.target as HTMLInputElement).checked)}
                />
              </td>
              <th scope="row">${f.folder || "(top folder)"}</th>
              <td>${f.files}</td>
              <td>${f.tag ? `#${f.tag}` : f.invalidTag ? "Inbox: the name cannot be a tag" : "Inbox"}</td>
            </tr>`,
          )}
        </tbody>
      </table>
    </section>`;
  }

  private fieldsSection(r: ImportReport): TemplateResult {
    if (r.fields.length === 0 && r.otherFrontMatterLines === 0) return html``;
    return html`<section class="import-section">
      <h3>Front-matter fields</h3>
      ${r.fields.length > 0
        ? html`<table>
            <thead>
              <tr>
                <th scope="col">Field</th>
                <th scope="col">Notes</th>
                <th scope="col">Examples</th>
                <th scope="col">Import as</th>
              </tr>
            </thead>
            <tbody>
              ${r.fields.map(
                (f) => html`<tr>
                  <th scope="row">
                    ${f.key} ${f.suspicious ? html`<span class="import-warning">Suspicious: ${f.suspicious}</span>` : nothing}
                  </th>
                  <td>${f.notes}</td>
                  <td>${f.examples.join("; ")}</td>
                  <td>
                    <select
                      aria-label=${`Import ${f.key} as`}
                      @change=${(e: Event) => {
                        this.fields = { ...this.fields, [f.key]: (e.target as HTMLSelectElement).value as FieldChoice };
                        this.replan();
                      }}
                    >
                      ${CHOICES.map((c) => html`<option value=${c.value} ?selected=${c.value === f.choice}>${c.label}</option>`)}
                    </select>
                  </td>
                </tr>`,
              )}
            </tbody>
          </table>`
        : nothing}
      ${r.otherFrontMatterLines > 0
        ? html`<p>${r.otherFrontMatterLines} front-matter lines are not fields; they are kept as text.</p>`
        : nothing}
    </section>`;
  }
}

function count(n: number, noun: string): string {
  return `${n} ${noun}${n === 1 ? "" : "s"}`;
}

/** A size in bytes, for people. */
function size(bytes: number): string {
  return bytes < 1024 * 1024 ? `${Math.max(1, Math.round(bytes / 1024))} KB` : `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

/** The notes an import creates and those it updates. */
function total(plan: ImportPlan): number {
  return plan.notes.length + plan.conversions.length;
}

/** How far an import got. */
function progress(plan: ImportPlan, done: number): string {
  const verb = plan.conversions.length === 0 ? "Imported" : plan.notes.length === 0 ? "Updated" : "Imported or updated";
  return `${verb} ${done} of ${count(total(plan), "note")}.`;
}

function paths(list: string[]): TemplateResult {
  return html`<ul class="import-paths">
    ${list.map((p) => html`<li>${p}</li>`)}
  </ul>`;
}

customElements.define("a4-import-dialog", ImportDialogElement);
