/**
 * The editor's part of writer mode (notes-spec §9): it marks the paragraph
 * and the sentence being written, which the stylesheet keeps bright while the
 * rest is dimmed, and holds the line being written at one height.
 */

import { syntaxTree } from "@codemirror/language";
import { StateEffect, StateField, type EditorState, type Extension, type Range, type Transaction } from "@codemirror/state";
import { Decoration, EditorView, ViewPlugin, type DecorationSet, type ViewUpdate } from "@codemirror/view";
import { sentenceAt } from "./sentence.js";

/** Where the line being written is held: this far down what is visible. */
const WRITING_HEIGHT = 0.45;
/** Smaller moves than this are not worth a scroll. */
const SCROLL_SLACK = 3;

/** How often a scroll made at once is checked again. */
const SETTLE_CHECKS = 5;

/** Turns writer mode on or off. */
export const setWriting = StateEffect.define<boolean>();

const writingField = StateField.define<boolean>({
  create: () => false,
  update: (on, tr) => tr.effects.reduce((v, e) => (e.is(setWriting) ? e.value : v), on),
});

const writingLine = Decoration.line({ class: "cm-writing-line" });
const writingSentence = Decoration.mark({ class: "cm-writing-sentence" });

/** Blocks of Markdown that are written as one; anything else is taken a line at a time. */
const BLOCKS = new Set(["Paragraph", "Task", "FencedCode", "CodeBlock", "Table", "HTMLBlock", "SetextHeading1", "SetextHeading2"]);

/** The paragraph at a position: its Markdown block, or the line where there is none. */
function paragraphAt(state: EditorState, position: number): { from: number; to: number } {
  const line = state.doc.lineAt(position);
  const text = line.text.trimEnd();
  // The title is the first line that is not blank (notes-spec §4.1), even
  // when the text goes on right below it.
  const isTitle = (from: number) => state.sliceDoc(0, from).trim() === "";
  if (text === "" || isTitle(line.from)) return line;
  for (let node: ReturnType<ReturnType<typeof syntaxTree>["resolveInner"]> | null = syntaxTree(state).resolveInner(line.from + text.length, -1); node; node = node.parent) {
    if (!BLOCKS.has(node.name)) continue;
    let from = node.from;
    if (isTitle(state.doc.lineAt(from).from)) from = Math.min(line.from, state.doc.lineAt(from).to + 1);
    return { from, to: node.to };
  }
  return line;
}

/** Marks the paragraphs and the sentences the selection is in. */
function writingDecorations(state: EditorState): DecorationSet {
  if (!state.field(writingField)) return Decoration.none;
  const { from, to } = state.selection.main;
  const first = paragraphAt(state, from);
  const last = to === from ? first : paragraphAt(state, to);
  const found: Range<Decoration>[] = [];
  for (let n = state.doc.lineAt(first.from).number; n <= state.doc.lineAt(last.to).number; n++) found.push(writingLine.range(state.doc.line(n).from));
  const start = first.from + sentenceAt(state.sliceDoc(first.from, first.to), from - first.from).from;
  const end = last.from + sentenceAt(state.sliceDoc(last.from, last.to), to - last.from).to;
  if (start < end) found.push(writingSentence.range(start, end));
  return Decoration.set(found, true);
}

/**
 * Scrolls the line with the cursor to its height: at once, as when writer
 * mode starts, or smoothly, as while writing.
 */
export function holdLine(view: EditorView, smooth: boolean, checks = SETTLE_CHECKS): void {
  // The editor asks for scrolling in the middle of an update, when its
  // layout cannot be read yet, so this waits for its next measurement.
  view.requestMeasure({
    key: holdLine,
    read: () => {
      const scroller = view.dom.closest<HTMLElement>(".note-section");
      if (!scroller || !view.state.field(writingField)) return null;
      const { head } = view.state.selection.main;
      const block = view.lineBlockAt(head);
      const line = view.coordsAtPos(head) ?? { top: view.documentTop + block.top, bottom: view.documentTop + block.bottom };
      const by = (line.top + line.bottom) / 2 - scroller.getBoundingClientRect().top - scroller.clientHeight * WRITING_HEIGHT;
      return { scroller, by };
    },
    write: (found) => {
      if (!found || Math.abs(found.by) < SCROLL_SLACK) return;
      const calm = !smooth || matchMedia("(prefers-reduced-motion: reduce)").matches;
      found.scroller.scrollBy({ top: found.by, behavior: calm ? "instant" : "smooth" });
      // The editor guesses the heights of lines it has not drawn. Once a jump
      // has drawn them, the line may be elsewhere.
      if (calm && checks > 0) requestAnimationFrame(() => holdLine(view, smooth, checks - 1));
    },
  });
}

/** Whether the user typed or moved the cursor with the keyboard, rather than clicked. */
export function isWriting(tr: Transaction): boolean {
  return tr.isUserEvent("input") || tr.isUserEvent("delete") || tr.isUserEvent("undo") || tr.isUserEvent("redo") || tr.isUserEvent("move") || (tr.isUserEvent("select") && !tr.isUserEvent("select.pointer"));
}

export function writerMode(): Extension {
  return [
    writingField,
    ViewPlugin.fromClass(
      class {
        decorations: DecorationSet;
        constructor(view: EditorView) {
          this.decorations = writingDecorations(view.state);
        }
        update(u: ViewUpdate) {
          const turned = u.state.field(writingField) !== u.startState.field(writingField);
          if (turned || u.docChanged || u.selectionSet || syntaxTree(u.state) !== syntaxTree(u.startState)) this.decorations = writingDecorations(u.state);
        }
      },
      { decorations: (v) => v.decorations },
    ),
    // The editor asks for this after typing and after moving the cursor with
    // the keyboard, but not after a click or an edit from another device, so
    // those never move the text.
    EditorView.scrollHandler.of((view) => {
      if (!view.state.field(writingField)) return false;
      holdLine(view, true);
      return true;
    }),
  ];
}
