/**
 * How writer mode looks on this device (notes-spec §9): what stays bright
 * while writing, and the typeface. Kept in localStorage, so every tab of the
 * device shares the choices.
 */

const WRITING_FOCUS = ["paragraph", "sentence", "off"] as const;
export type WritingFocus = (typeof WRITING_FOCUS)[number];

const TYPEFACES = ["system", "serif", "mono"] as const;
export type Typeface = (typeof TYPEFACES)[number];

const FOCUS_KEY = "a4-notes-writing-focus";
const TYPEFACE_KEY = "a4-notes-writing-typeface";

/** The stored choice, or the first one, the default. */
function read<T extends string>(key: string, choices: readonly T[]): T {
  const stored = localStorage.getItem(key);
  return choices.find((c) => c === stored) ?? choices[0];
}

export function writingFocus(): WritingFocus {
  return read(FOCUS_KEY, WRITING_FOCUS);
}

export function setWritingFocus(choice: WritingFocus): void {
  localStorage.setItem(FOCUS_KEY, choice);
}

export function typeface(): Typeface {
  return read(TYPEFACE_KEY, TYPEFACES);
}

export function setTypeface(choice: Typeface): void {
  localStorage.setItem(TYPEFACE_KEY, choice);
}

/** Calls back when another tab changed a choice; returns how to stop. */
export function onWritingChoices(changed: () => void): () => void {
  const listener = (event: StorageEvent) => {
    if (event.key === FOCUS_KEY || event.key === TYPEFACE_KEY || event.key === null) changed();
  };
  addEventListener("storage", listener);
  return () => removeEventListener("storage", listener);
}
