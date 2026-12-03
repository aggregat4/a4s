/**
 * The note editor (notes-spec §7): CodeMirror 6 with Markdown, one surface
 * for reading and writing. Syntax characters stay in the text and are only
 * de-emphasized. Styles come from the stylesheet through class names: the
 * `tok-*` classes of the class highlighter and the `cm-*` classes below.
 *
 * The editor works in UTF-16 offsets and the note in code points; local
 * edits are passed on as code point replacements, and text merged from
 * elsewhere comes in as a diff, outside the undo history.
 */

import { defaultKeymap, history, historyKeymap } from "@codemirror/commands";
import { markdown, markdownLanguage } from "@codemirror/lang-markdown";
import { syntaxHighlighting, syntaxTree } from "@codemirror/language";
import { Annotation, EditorState, RangeSetBuilder, StateEffect, StateField, Transaction, type Range } from "@codemirror/state";
import { Decoration, EditorView, ViewPlugin, keymap, type DecorationSet, type ViewUpdate } from "@codemirror/view";
import { classHighlighter } from "@lezer/highlight";
import { tagOccurrences } from "../../domain/derive.js";
import { matchRanges } from "../../domain/search.js";
import type { TextEdit } from "../../domain/tag-edits.js";
import { diff, toCodePoints, toUtf16 } from "./text-sync.js";

export type NoteEditorOptions = {
  text: string;
  /** Search words to highlight. */
  terms: string[];
  /** A local edit, as replacements in code points applied in order. */
  onEdit: (edits: TextEdit[]) => void;
  /** The link at the cursor changed: its URL, or null. */
  onLink: (url: string | null) => void;
  onBlur: () => void;
};

/** Marks transactions that bring in text merged from elsewhere. */
const merged = Annotation.define<boolean>();

/** The search words to highlight. */
const setTerms = StateEffect.define<string[]>();
const termsField = StateField.define<string[]>({
  create: () => [],
  update: (terms, tr) => tr.effects.reduce((t, e) => (e.is(setTerms) ? e.value : t), terms),
});

const title = Decoration.line({ class: "cm-title" });
const headings = [1, 2, 3, 4, 5, 6].map((n) => Decoration.line({ class: `cm-heading cm-heading-${n}` }));
const codeLine = Decoration.line({ class: "cm-code-line" });
const quoteLine = Decoration.line({ class: "cm-quote-line" });
const tag = Decoration.mark({ class: "cm-tag" });
const inlineCode = Decoration.mark({ class: "cm-inline-code" });
const match = Decoration.mark({ class: "cm-search-match" });

export class NoteEditor {
  private readonly view: EditorView;

  constructor(parent: HTMLElement, private readonly options: NoteEditorOptions) {
    const decorations = ViewPlugin.fromClass(
      class {
        decorations: DecorationSet;
        constructor(view: EditorView) {
          this.decorations = decorate(view.state);
        }
        update(u: ViewUpdate) {
          const termsChanged = u.state.field(termsField) !== u.startState.field(termsField);
          if (u.docChanged || termsChanged || syntaxTree(u.state) !== syntaxTree(u.startState)) {
            this.decorations = decorate(u.state);
          }
        }
      },
      { decorations: (v) => v.decorations },
    );
    this.view = new EditorView({
      parent,
      state: EditorState.create({
        doc: options.text,
        extensions: [
          termsField.init(() => options.terms),
          history(),
          markdown({ base: markdownLanguage }),
          keymap.of([...defaultKeymap, ...historyKeymap]),
          syntaxHighlighting(classHighlighter),
          EditorView.lineWrapping,
          EditorView.contentAttributes.of({ "aria-label": "Note text", spellcheck: "true", autocapitalize: "sentences" }),
          decorations,
          EditorView.updateListener.of((u) => this.updated(u)),
          EditorView.domEventHandlers({
            click: (event, view) => this.openLinkOnModifierClick(event, view),
            blur: () => options.onBlur(),
          }),
        ],
      }),
    });
  }

  text(): string {
    return this.view.state.doc.toString();
  }

  focus(): void {
    this.view.focus();
  }

  /** Puts the cursor at the end of the text. */
  focusEnd(): void {
    this.view.dispatch({ selection: { anchor: this.view.state.doc.length } });
    this.view.focus();
  }

  /** Shows text merged from elsewhere, keeping the cursor where it is. */
  setText(text: string): void {
    const d = diff(this.text(), text);
    if (!d) return;
    this.view.dispatch({
      changes: d,
      annotations: [merged.of(true), Transaction.addToHistory.of(false)],
    });
  }

  /** Applies edits in code points as one local, undoable change. */
  edit(edits: TextEdit[]): void {
    for (const e of edits) {
      const text = this.text();
      this.view.dispatch({
        changes: { from: toUtf16(text, e.from), to: toUtf16(text, e.to), insert: e.insert },
        userEvent: "input",
      });
    }
  }

  setTerms(terms: string[]): void {
    if (terms.join(" ") === this.view.state.field(termsField).join(" ")) return;
    this.view.dispatch({ effects: setTerms.of(terms) });
  }

  destroy(): void {
    this.view.destroy();
  }

  private updated(u: ViewUpdate): void {
    for (const tr of u.transactions) {
      if (!tr.docChanged || tr.annotation(merged)) continue;
      // Changes are reported in offsets of the old text; applying them last
      // first keeps the earlier offsets valid.
      const before = tr.startState.doc.toString();
      const edits: TextEdit[] = [];
      tr.changes.iterChanges((fromA, toA, _fromB, _toB, inserted) => {
        edits.push({ from: toCodePoints(before, fromA), to: toCodePoints(before, toA), insert: inserted.toString() });
      });
      this.options.onEdit(edits.reverse());
    }
    if (u.docChanged || u.selectionSet) this.options.onLink(linkAt(u.state, u.state.selection.main.head));
  }

  private openLinkOnModifierClick(event: MouseEvent, view: EditorView): boolean {
    if (!(event.ctrlKey || event.metaKey)) return false;
    const pos = view.posAtCoords({ x: event.clientX, y: event.clientY });
    const url = pos === null ? null : linkAt(view.state, pos);
    if (!url) return false;
    event.preventDefault();
    window.open(url, "_blank", "noopener");
    return true;
  }
}

/** The URL of the link at a position: a bare URL, an autolink or a Markdown link. */
function linkAt(state: EditorState, pos: number): string | null {
  const tree = syntaxTree(state);
  for (const side of [1, -1] as const) {
    for (let node: ReturnType<typeof tree.resolveInner> | null = tree.resolveInner(pos, side); node; node = node.parent) {
      if (node.name === "URL") return safeUrl(state.sliceDoc(node.from, node.to));
      if (node.name === "Link" || node.name === "Autolink") {
        const url = node.getChild("URL");
        return url ? safeUrl(state.sliceDoc(url.from, url.to)) : null;
      }
    }
  }
  return null;
}

/** Only web and mail links are opened. */
function safeUrl(url: string): string | null {
  const u = url.replace(/^<|>$/g, "");
  return /^(https?:|mailto:)/i.test(u) ? u : /^www\./i.test(u) ? `https://${u}` : null;
}

function decorate(state: EditorState): DecorationSet {
  const doc = state.doc;
  const text = doc.toString();
  const lines: Range<Decoration>[] = [];
  const marks: Range<Decoration>[] = [];

  // The title is the first line that is not blank (notes-spec §4.1).
  for (let i = 1; i <= doc.lines; i++) {
    const line = doc.line(i);
    if (line.text.trim() !== "") {
      lines.push(title.range(line.from));
      break;
    }
  }
  syntaxTree(state).iterate({
    enter(node) {
      if (node.name === "InlineCode") {
        marks.push(inlineCode.range(node.from, node.to));
        return false;
      }
      const heading = /^(?:ATXHeading|SetextHeading)(\d)$/.exec(node.name);
      const deco = heading ? headings[Number(heading[1]) - 1] : node.name === "FencedCode" || node.name === "CodeBlock" ? codeLine : node.name === "Blockquote" ? quoteLine : null;
      if (!deco) return;
      for (let at = doc.lineAt(node.from).number; at <= doc.lineAt(node.to).number; at++) lines.push(deco.range(doc.line(at).from));
      return deco === quoteLine || heading ? false : undefined;
    },
  });

  const tags = tagOccurrences(text);
  let cp = 0;
  let utf16 = 0;
  const advance = (to: number) => {
    // Offsets are sorted, so one walk through the text converts them all.
    while (cp < to && utf16 < text.length) {
      const c = text.charCodeAt(utf16);
      utf16 += c >= 0xd800 && c <= 0xdbff && utf16 + 1 < text.length ? 2 : 1;
      cp++;
    }
    return utf16;
  };
  for (const t of tags) {
    const from = advance(t.start);
    marks.push(tag.range(from, advance(t.end)));
  }
  for (const [from, to] of matchRanges(text, state.field(termsField))) marks.push(match.range(from, to));

  const builder = new RangeSetBuilder<Decoration>();
  const all = [...lines, ...marks].sort((a, b) => a.from - b.from || a.value.startSide - b.value.startSide);
  for (const r of all) builder.add(r.from, r.to, r.value);
  return builder.finish();
}
