import { html, render } from "lit";

type Shortcut = { keys: string[]; does: string };

/** Whether this is an Apple device, where ⌘ takes Ctrl's place. */
const apple = /Mac|iPhone|iPad/.test(navigator.platform);
const MOD = apple ? "⌘" : "Ctrl";

/** Every key Notes answers to, by where it works (notes-spec §9). */
const GROUPS: { name: string; shortcuts: Shortcut[] }[] = [
  {
    name: "Anywhere",
    shortcuts: [
      { keys: ["n"], does: "New note" },
      { keys: ["/"], does: "Search" },
      { keys: ["j"], does: "Next note in the list" },
      { keys: ["k"], does: "Previous note in the list" },
      { keys: ["Enter"], does: "Edit the selected note" },
      { keys: ["?"], does: "Show these shortcuts" },
    ],
  },
  {
    name: "In the search box",
    shortcuts: [
      { keys: ["↓"], does: "Next note" },
      { keys: ["↑"], does: "Previous note" },
      { keys: ["Enter"], does: "Open the selected note" },
      { keys: ["Esc"], does: "Clear the search" },
    ],
  },
  {
    name: "Sorting the Inbox",
    shortcuts: [
      { keys: ["1", "–", "5"], does: "Apply a suggested tag" },
      { keys: ["t"], does: "Type a tag" },
      { keys: ["f"], does: "File without tag" },
      { keys: ["s"], does: "Skip" },
      { keys: ["d"], does: "Move to Trash" },
    ],
  },
  {
    name: "Writer mode",
    shortcuts: [
      { keys: ["w"], does: "Write, with only the note on the screen" },
      { keys: [MOD, "Shift", "Enter"], does: "The same, while typing" },
      { keys: ["Esc"], does: "Leave writer mode" },
    ],
  },
  {
    name: "In a note",
    shortcuts: [
      { keys: [MOD, "click"], does: "Open a link" },
      { keys: [MOD, "Z"], does: "Undo" },
      { keys: [MOD, "Shift", "Z"], does: "Redo" },
    ],
  },
];

/** The keyboard shortcuts, opened with `?` (notes-spec §9). */
export class ShortcutsDialogElement extends HTMLElement {
  connectedCallback(): void {
    render(
      html`<dialog
        class="dialog shortcuts-dialog"
        aria-labelledby="shortcuts-title"
        @keydown=${(e: KeyboardEvent) => {
          if (e.key === "?") {
            e.preventDefault();
            this.dialog.close();
          }
        }}
      >
        <h2 id="shortcuts-title">Keyboard shortcuts</h2>
        <div class="shortcut-groups">
          ${GROUPS.map(
            (g, i) => html`<section aria-labelledby=${`shortcuts-${i}`}>
              <h3 id=${`shortcuts-${i}`}>${g.name}</h3>
              <dl>
                ${g.shortcuts.map(
                  (s) => html`<div>
                    <dt>${s.keys.map((k) => (k === "–" || k === "click" ? html`<span>${k}</span>` : html`<kbd>${k}</kbd>`))}</dt>
                    <dd>${s.does}</dd>
                  </div>`,
                )}
              </dl>
            </section>`,
          )}
        </div>
        <div class="dialog-actions">
          <button type="button" class="primary" @click=${() => this.dialog.close()}>Close</button>
        </div>
      </dialog>`,
      this,
    );
  }

  private get dialog(): HTMLDialogElement {
    return this.querySelector("dialog")!;
  }

  /** Opens the dialog, or closes it when it is open, as `?` does. */
  toggle(): void {
    if (this.dialog.open) this.dialog.close();
    else this.dialog.showModal();
  }
}

customElements.define("a4-shortcuts-dialog", ShortcutsDialogElement);
