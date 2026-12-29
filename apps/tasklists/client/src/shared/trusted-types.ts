import { noChange } from "lit";
import { Directive, directive } from "lit/directive.js";
import { setCommittedValue } from "lit/directive-helpers.js";
import type { PropertyPart } from "lit/directive.js";

// The server's Content-Security-Policy turns on Trusted Types: the browser
// takes markup and script addresses only from the policies made here (and
// Lit's own), never as plain strings. Policy names must match those in
// server/cmd/server/main.go. Browsers without Trusted Types get the strings.

const SERVICE_WORKER_URL = "./sw.js";

const markupPolicy = window.trustedTypes?.createPolicy("task-markup", {
  createHTML: (markup) => markup,
});

const serviceWorkerPolicy = window.trustedTypes?.createPolicy("service-worker", {
  createScriptURL: () => SERVICE_WORKER_URL,
});

export const serviceWorkerURL = () =>
  serviceWorkerPolicy?.createScriptURL("") ?? SERVICE_WORKER_URL;

/**
 * Sets `.innerHTML` to task text as markup, which the caller must have escaped.
 * Like Lit's `live`, it compares with what the element holds now, since editing
 * changes that. `live` itself does not work here: a trusted value never equals
 * the string in the element, so it would replace the content on every render.
 */
class TaskMarkupDirective extends Directive {
  render(markup: string) {
    return markupPolicy?.createHTML(markup) ?? markup;
  }

  update(part: PropertyPart, [markup]: [string]) {
    if (part.element.innerHTML === markup) return noChange;
    // Lit would skip a value equal to the last one it set.
    setCommittedValue(part);
    return this.render(markup);
  }
}

export const taskMarkup = directive(TaskMarkupDirective);
