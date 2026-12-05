import { html, nothing, render } from "lit";
import { signInUrl } from "../../app/account.js";
import type { SyncEngine } from "../../app/sync.js";
import { dateTimeLabel } from "../format.js";

export type SettingsSetup = {
  sync: SyncEngine;
  device: string;
  /** Whether the browser keeps the database (notes-spec §5.7); undefined when not known. */
  storagePersisted: () => Promise<boolean | undefined>;
  signOut: () => Promise<void>;
};

type Info = { bound: string | undefined; lastSynced: string | undefined; persisted: boolean | undefined };

/**
 * Settings (notes-spec §5.6, §5.7): the account, when this device last
 * synced and what waits to sync, and whether the browser keeps the notes.
 * It also holds the rarely used Obsidian import and Markdown export (§10),
 * which it asks for with the `import-notes` and `export-notes` events.
 */
export class SettingsDialogElement extends HTMLElement {
  private app!: SettingsSetup;
  private info: Info | null = null;

  setup(app: SettingsSetup): void {
    this.app = app;
    this.renderView();
  }

  private get dialog(): HTMLDialogElement {
    return this.querySelector("dialog")!;
  }

  async open(): Promise<void> {
    await this.refresh();
    if (!this.dialog.open) this.dialog.showModal();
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
    this.dispatchEvent(new CustomEvent("export-notes", { bubbles: true }));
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
            </dl>`
          : nothing}
        <section class="settings-section" aria-labelledby="settings-notes-title">
          <h3 id="settings-notes-title">Import and export</h3>
          <div class="settings-tools">
            <button type="button" @click=${() => this.importNotes()}>Import from Obsidian…</button>
            <button type="button" @click=${() => this.exportNotes()}>Export all notes</button>
          </div>
        </section>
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
