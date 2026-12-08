import { html, nothing, render, type TemplateResult } from "lit";
import { signInUrl } from "../../app/account.js";
import { appearance, setAppearance, type Appearance } from "../../app/appearance.js";
import { APP_VERSION, serverVersion } from "../../app/version.js";
import type { SyncEngine } from "../../app/sync.js";
import type { MissingAttachment } from "../../domain/markdown-export.js";
import { dateTimeLabel } from "../format.js";
import "./share-setup.js";
import type { ShareSetupElement } from "./share-setup.js";

export type SettingsSetup = {
  sync: SyncEngine;
  device: string;
  /** Whether the browser keeps the database (notes-spec §5.7); undefined when not known. */
  storagePersisted: () => Promise<boolean | undefined>;
  signOut: () => Promise<void>;
};

type Info = { bound: string | undefined; lastSynced: string | undefined; persisted: boolean | undefined };

/** How the last export went, as the app reports it. */
export type ExportResult = { missing: MissingAttachment[] } | { error: string };

type Exporting = { name: "idle" } | { name: "running" } | ({ name: "done" } & ExportResult);

/**
 * Settings (notes-spec §5.6, §5.7): the account, when this device last
 * synced and what waits to sync, and whether the browser keeps the notes.
 * It chooses light or dark (§9), and, signed in, sets up sharing from
 * iPhone and iPad (§8). It says which release the app on this device and
 * the server are.
 * It also holds the rarely used Obsidian import and Markdown export (§10),
 * which it asks for with the `import-notes` and `export-notes` events. The
 * app reports how an export went with exported().
 */
export class SettingsDialogElement extends HTMLElement {
  private app!: SettingsSetup;
  private info: Info | null = null;
  private exporting: Exporting = { name: "idle" };
  /** The server's release, asked for each time the dialog opens; undefined until it answers. */
  private server: string | null | undefined;

  setup(app: SettingsSetup): void {
    this.app = app;
    this.renderView();
  }

  private get dialog(): HTMLDialogElement {
    return this.querySelector("dialog")!;
  }

  async open(): Promise<void> {
    if (this.exporting.name === "done") this.exporting = { name: "idle" };
    void serverVersion().then((version) => {
      this.server = version;
      this.renderView();
    });
    await this.refresh();
    if (!this.dialog.open) this.dialog.showModal();
    // A token made before is not shown again.
    const shares = this.querySelector<ShareSetupElement>("a4-share-setup");
    if (shares) await shares.load();
  }

  /** Reads what the dialog shows again; called when sync status changes. */
  async refresh(): Promise<void> {
    const [bound, lastSynced, persisted] = await Promise.all([this.app.sync.boundAccount(), this.app.sync.lastSynced(), this.app.storagePersisted()]);
    this.info = { bound, lastSynced, persisted };
    this.renderView();
  }

  /** Asks for the import, which opens a dialog of its own in place of this one. */
  private importNotes(): void {
    this.dialog.close();
    this.dispatchEvent(new CustomEvent("import-notes", { bubbles: true }));
  }

  private exportNotes(): void {
    this.exporting = { name: "running" };
    this.renderView();
    this.dispatchEvent(new CustomEvent("export-notes", { bubbles: true }));
  }

  /** Shows how the export went: what it could not include, or why it failed. */
  exported(result: ExportResult): void {
    this.exporting = { name: "done", ...result };
    this.renderView();
  }

  private exportReport(): TemplateResult | typeof nothing {
    const e = this.exporting;
    if (e.name === "running") return html`<p role="status">Exporting…</p>`;
    if (e.name !== "done") return nothing;
    if ("error" in e) return html`<p class="export-error" role="alert">The export failed: ${e.error}</p>`;
    if (e.missing.length === 0) return nothing;
    return html`<p role="status">
        ${e.missing.length === 1 ? "1 attachment is" : `${e.missing.length} attachments are`} missing from the export, as neither
        this device nor the server has ${e.missing.length === 1 ? "it" : "them"}:
      </p>
      <ul class="export-missing">
        ${e.missing.map((m) => html`<li>${m.note}: ${m.path}</li>`)}
      </ul>`;
  }

  private async signOut(): Promise<void> {
    await this.app.signOut();
    this.app.sync.request();
  }

  private renderView(): void {
    const info = this.info;
    const status = this.app?.sync.status();
    const signedIn = this.app?.sync.signedInAccount() ?? null;
    const pending = status?.pending ?? 0;
    render(
      html`<dialog class="dialog settings-dialog" aria-labelledby="settings-title">
        <h2 id="settings-title">Settings</h2>
        ${info && status
          ? html`<dl class="settings-list">
              <div><dt>Signed in as</dt><dd>${signedIn ?? "Not signed in"}</dd></div>
              <div>
                <dt>Notes on this device belong to</dt>
                <dd>${info.bound ?? "No account yet. They join the first account that signs in."}</dd>
              </div>
              <div><dt>Last synced</dt><dd>${info.lastSynced ? dateTimeLabel(info.lastSynced) : "Never"}</dd></div>
              <div>
                <dt>Waiting to sync</dt>
                <dd>${pending === 0 ? "Nothing" : pending === 1 ? "1 change" : `${pending} changes`}</dd>
              </div>
              <div><dt>Device</dt><dd>${this.app.device}</dd></div>
              <div>
                <dt>Storage</dt>
                <dd>
                  ${info.persisted === true
                    ? "Kept: the browser does not clear these notes on its own."
                    : info.persisted === false
                      ? "The browser may clear these notes when space runs low. Notes that have synced are kept on the server."
                      : "Not known."}
                </dd>
              </div>
              <div><dt>App version</dt><dd>${APP_VERSION}</dd></div>
              <div><dt>Server version</dt><dd>${this.server === undefined ? "…" : (this.server ?? "Not known while offline.")}</dd></div>
            </dl>`
          : nothing}
        <fieldset class="settings-section appearance">
          <legend>Appearance</legend>
          ${(
            [
              ["system", "As the system"],
              ["light", "Light"],
              ["dark", "Dark"],
            ] as [Appearance, string][]
          ).map(
            ([value, label]) =>
              html`<label
                ><input
                  type="radio"
                  name="appearance"
                  .value=${value}
                  .checked=${appearance() === value}
                  @change=${() => setAppearance(value)}
                />
                ${label}</label
              >`,
          )}
        </fieldset>
        <section class="settings-section" aria-labelledby="settings-notes-title">
          <h3 id="settings-notes-title">Import and export</h3>
          <div class="settings-tools">
            <button type="button" @click=${() => this.importNotes()}>Import from Obsidian…</button>
            <button type="button" ?disabled=${this.exporting.name === "running"} @click=${() => this.exportNotes()}>Export all notes</button>
          </div>
          ${this.exportReport()}
        </section>
        ${signedIn === null ? nothing : html`<a4-share-setup></a4-share-setup>`}
        <div class="dialog-actions">
          <button type="button" @click=${() => this.app.sync.request()}>Sync now</button>
          ${signedIn === null
            ? html`<button type="button" @click=${() => location.assign(signInUrl)}>Sign in</button>`
            : html`<button type="button" @click=${() => void this.signOut()}>Sign out</button>`}
          <button type="button" class="primary" @click=${() => this.dialog.close()}>Close</button>
        </div>
      </dialog>`,
      this,
    );
  }
}

customElements.define("a4-settings-dialog", SettingsDialogElement);
