import { html, nothing, render, type TemplateResult } from "lit";
import { createShareToken, revokeShareToken, shareAddress, shareTokens, type ShareToken } from "../../app/share-tokens.js";

type Made = ShareToken & { token: string };

/** The device a new Shortcut is most likely for. */
function deviceGuess(): string {
  return /iPad/.test(navigator.userAgent) ? "iPad" : "iPhone";
}

function timeZones(): string[] {
  const here = Intl.DateTimeFormat().resolvedOptions().timeZone;
  const zones = typeof Intl.supportedValuesOf === "function" ? Intl.supportedValuesOf("timeZone") : [];
  return zones.includes(here) ? zones : [here, ...zones];
}

function dayLabel(timestamp: string): string {
  return new Intl.DateTimeFormat(undefined, { dateStyle: "medium" }).format(new Date(timestamp));
}

/**
 * Sharing from iPhone and iPad (notes-spec §8, §12): the share tokens the
 * iOS Shortcut uses, a form to make one, and how to set the Shortcut up.
 * A new token is shown once, until the dialog closes. Settings shows it to
 * signed-in users and calls load() when it opens.
 */
export class ShareSetupElement extends HTMLElement {
  private tokens: ShareToken[] | null = null;
  private made: Made | null = null;
  private problem: string | null = null;
  private copied = false;

  connectedCallback(): void {
    this.renderView();
  }

  /** Reads the tokens again, and forgets a token shown before. */
  async load(): Promise<void> {
    this.made = null;
    this.copied = false;
    await this.attempt(async () => {
      this.tokens = await shareTokens();
    });
  }

  private async attempt(work: () => Promise<void>): Promise<void> {
    this.problem = null;
    try {
      await work();
    } catch (err) {
      this.problem = err instanceof TypeError ? "Notes could not reach the server." : `Notes could not do that: ${err instanceof Error ? err.message : String(err)}.`;
    }
    this.renderView();
  }

  private async make(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    const form = event.currentTarget as HTMLFormElement;
    const data = new FormData(form);
    await this.attempt(async () => {
      this.made = await createShareToken(String(data.get("label")), String(data.get("timeZone")));
      this.copied = false;
      this.tokens = [...(this.tokens ?? []), this.made];
    });
  }

  private async revoke(token: ShareToken): Promise<void> {
    await this.attempt(async () => {
      await revokeShareToken(token.id);
      this.tokens = (this.tokens ?? []).filter((t) => t.id !== token.id);
      if (this.made?.id === token.id) this.made = null;
    });
  }

  private async copy(token: string): Promise<void> {
    await navigator.clipboard.writeText(token);
    this.copied = true;
    this.renderView();
  }

  private steps(token: TemplateResult): TemplateResult {
    return html`<ol class="share-steps">
      <li>In the Shortcuts app, make a new shortcut and name it <strong>Notes</strong>.</li>
      <li>In its details, turn on <strong>Show in Share Sheet</strong>, receiving any kind of item.</li>
      <li>If you want to add a comment when you share, add <strong>Ask for Input</strong>, with the prompt “Comment”.</li>
      <li>
        Add <strong>Get Contents of URL</strong>, with the address <code>${shareAddress()}</code>. Tap the arrow beside the address to show its
        options, and set:
        <ul>
          <li><strong>Method</strong> to POST</li>
          <li><strong>Headers</strong>: add <code>Authorization</code>, with the value <code>Bearer ${token}</code></li>
          <li>
            <strong>Request Body</strong> to Form, with these fields, whose values are among the variables above the keyboard:
            <ul>
              <li><code>text</code>, of type Text: Shortcut Input</li>
              <li><code>files</code>, of type File: Shortcut Input</li>
              <li><code>comment</code>, of type Text: Provided Input, if you added Ask for Input</li>
            </ul>
          </li>
        </ul>
      </li>
      <li>
        Add <strong>Show Content</strong> (called Show Result before iOS 26), showing Contents of URL, so the Shortcut says when the note is
        saved, or what went wrong.
      </li>
    </ol>
    <p class="share-note">The Shortcut needs a network connection. A shared item becomes a note in the Inbox on every device.</p>`;
  }

  private tokenList(): TemplateResult | typeof nothing {
    if (this.tokens === null || this.tokens.length === 0) return nothing;
    return html`<ul class="share-tokens" aria-label="Share tokens">
      ${this.tokens.map(
        (t) => html`<li>
          <div>
            <strong>${t.label}</strong>
            <span class="share-token-info"
              >${t.timeZone} · made ${dayLabel(t.createdAt)} · ${t.lastUsedAt ? `last used ${dayLabel(t.lastUsedAt)}` : "never used"}</span
            >
          </div>
          <button type="button" aria-label=${`Revoke ${t.label}'s share token`} @click=${() => void this.revoke(t)}>Revoke</button>
        </li>`,
      )}
    </ul>`;
  }

  private madeView(made: Made): TemplateResult {
    return html`<div class="share-made" role="status">
      <p>Here is the share token for ${made.label}. Copy it into the Shortcut now: Notes does not show it again.</p>
      <p class="share-token-value">
        <label>Share token <input readonly .value=${made.token} @focus=${(e: FocusEvent) => (e.target as HTMLInputElement).select()} /></label>
        <button type="button" @click=${() => void this.copy(made.token)}>${this.copied ? "Copied" : "Copy"}</button>
      </p>
      ${this.steps(html`${made.token}`)}
    </div>`;
  }

  private renderView(): void {
    const here = Intl.DateTimeFormat().resolvedOptions().timeZone;
    render(
      html`<section class="settings-section" aria-labelledby="share-setup-title">
        <h3 id="share-setup-title">Sharing from iPhone and iPad</h3>
        <p class="share-setup-intro">
          On iPhone and iPad, items are shared into Notes through a Shortcut, which sends them to the server with a share token. Make a token
          for each device.
        </p>
        ${this.problem ? html`<p class="share-problem" role="alert">${this.problem}</p>` : nothing} ${this.tokenList()}
        ${this.made
          ? this.madeView(this.made)
          : html`<form class="share-form" @submit=${(e: SubmitEvent) => void this.make(e)}>
                <label>Device <input name="label" required maxlength="64" .value=${deviceGuess()} /></label>
                <label
                  >Time zone
                  <select name="timeZone">
                    ${timeZones().map((z) => html`<option value=${z} ?selected=${z === here}>${z}</option>`)}
                  </select>
                </label>
                <button type="submit">Make a share token</button>
              </form>
              <details class="share-help">
                <summary>How to set up the Shortcut</summary>
                ${this.steps(html`<var>token</var>`)}
              </details>`}
      </section>`,
      this,
    );
  }
}

customElements.define("a4-share-setup", ShareSetupElement);
