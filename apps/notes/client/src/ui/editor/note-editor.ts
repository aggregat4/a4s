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
import { Decoration, EditorView, ViewPlugin, WidgetType, keymap, type DecorationSet, type ViewUpdate } from "@codemirror/view";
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
  /** The link at the cursor changed: the link, or null. */
  onLink: (link: NoteLink | null) => void;
  onBlur: () => void;
  /** The URL to show an attached image from, or null when there is none (notes-spec §11). */
  imageUrl: (hash: string) => Promise<string | null>;
  /** Files pasted or dropped at a position, in UTF-16 offsets. */
  onFiles: (files: File[], at: number) => void;
  /** An attachment link to open, by modifier-click. */
  onOpenFile: (hash: string, name: string) => void;
};

/** A link in a note: to the web or mail, or to an attachment. */
export type NoteLink = { url: string } | { file: string; name: string };

/** Attached images are shown below the line that embeds them (notes-spec §11). */
const IMAGE_REFERENCE = /!\[([^\]\n]*)\]\(attachments\/([0-9a-f]{64})(?:\.[a-z0-9]{1,10})?\)/g;
/** Shows attachments again, after one arrived. */
const refreshAttachments = StateEffect.define<null>();

/**
 * An attached image below its line, or a placeholder until it can be
 * shown. Equal widgets keep their element, so typing does not load the
 * image again.
 */
class AttachmentWidget extends WidgetType {
  constructor(
    readonly hash: string,
    readonly alt: string,
    readonly version: number,
    private readonly imageUrl: (hash: string) => Promise<string | null>,
  ) {
    super();
  }

  eq(other: AttachmentWidget): boolean {
    return other.hash === this.hash && other.alt === this.alt && other.version === this.version;
  }

  toDOM(): HTMLElement {
    const figure = document.createElement("figure");
    figure.className = "cm-attachment";
    const name = this.alt.trim() || "Image";
    const say = (cls: string, text: string) => {
      const p = document.createElement("p");
      p.className = cls;
      p.textContent = text;
      figure.replaceChildren(p);
    };
    say("cm-attachment-loading", `Loading ${name}…`);
    void this.imageUrl(this.hash).then(
      (url) => {
        if (!url) return say("cm-attachment-missing", `${name}: this image is not on this device yet.`);
        const img = document.createElement("img");
        img.alt = this.alt;
        img.src = url;
        img.onerror = () => say("cm-attachment-missing", `${name} could not be shown.`);
        figure.replaceChildren(img);
      },
      () => say("cm-attachment-missing", `${name}: this image is not on this device yet.`),
    );
    return figure;
  }
}

/** The attachment widgets of a text; `version` grows when attachments arrive. */
function attachmentWidgets(state: EditorState, version: number, imageUrl: (hash: string) => Promise<string | null>): DecorationSet {
  const builder = new RangeSetBuilder<Decoration>();
  for (let i = 1; i <= state.doc.lines; i++) {
    const line = state.doc.line(i);
    if (!line.text.includes("](attachments/")) continue;
    for (const m of line.text.matchAll(IMAGE_REFERENCE)) {
      builder.add(line.to, line.to, Decoration.widget({ widget: new AttachmentWidget(m[2], m[1], version, imageUrl), block: true, side: 1 }));
    }
  }
  return builder.finish();
}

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
/** The `(attachments/<hash>.<ext>)` of a reference: long, and only for the app. */
const attachmentTarget = Decoration.mark({ class: "cm-attachment-target" });
const ATTACHMENT_TARGET = /\]\((attachments\/[0-9a-f]{64}[^)\s]*)\)/g;
const inlineCode = Decoration.mark({ class: "cm-inline-code" });
const match = Decoration.mark({ class: "cm-search-match" });
/** A heading's marker, hung in the margin where the pane has room. */
const headingMarker = Decoration.mark({ class: "cm-heading-marker" });
/** A list item's marker, in a box of a fixed width. */
const listMarker = Decoration.mark({ class: "cm-list-marker" });
const listNumber = Decoration.mark({ class: "cm-list-marker cm-list-number" });
/** The spaces before a nested item's marker, in a box as wide as its nesting. */
const listIndent = Decoration.mark({ class: "cm-list-indent" });
/** Nesting deeper than this is laid out as this deep. */
const MAX_LIST_DEPTH = 6;
const listLines = new Map<string, Decoration>();

/**
 * The line of a list item that starts with its marker. Its classes give the
 * widths of the boxes before its text (notes-spec §7): the item's nesting
 * depth, its kind of marker, and whether it is a task. The items of a
 * numbered list share the width of its longest number, so their text lines
 * up.
 */
function listLine(depth: number, digits: number, task: boolean): Decoration {
  const kind = digits > 0 ? `cm-list-ordered-${Math.min(digits, 3)}` : "cm-list-bullet";
  const cls = `cm-list-line cm-list-depth-${Math.min(depth, MAX_LIST_DEPTH)} ${kind}${task ? " cm-list-task" : ""}`;
  let deco = listLines.get(cls);
  if (!deco) listLines.set(cls, (deco = Decoration.line({ class: cls })));
  return deco;
}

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
    // Block widgets come from a state field: the editor lays them out
    // before it draws, which a view plugin is too late for.
    let version = 0;
    const attachments = StateField.define<DecorationSet>({
      create: (state) => attachmentWidgets(state, version, options.imageUrl),
      update: (widgets, tr) => {
        const refresh = tr.effects.some((e) => e.is(refreshAttachments));
        if (refresh) version++;
        return tr.docChanged || refresh ? attachmentWidgets(tr.state, version, options.imageUrl) : widgets;
      },
      provide: (field) => EditorView.decorations.from(field),
    });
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
          attachments,
          EditorView.updateListener.of((u) => this.updated(u)),
          EditorView.domEventHandlers({
            click: (event, view) => this.openLinkOnModifierClick(event, view),
            blur: () => options.onBlur(),
            paste: (event, view) => this.takeFiles(event.clipboardData, view.state.selection.main.head, event),
            dragover: (event) => {
              // Lets files be dropped, instead of the browser opening them.
              if (event.dataTransfer?.types.includes("Files")) event.preventDefault();
              return false;
            },
            drop: (event, view) =>
              this.takeFiles(event.dataTransfer, view.posAtCoords({ x: event.clientX, y: event.clientY }) ?? view.state.selection.main.head, event),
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

  /** Shows attachments again, as when one has arrived from the server. */
  refreshAttachments(): void {
    this.view.dispatch({ effects: refreshAttachments.of(null) });
  }

  /** The cursor, in UTF-16 offsets. */
  cursor(): number {
    return this.view.state.selection.main.head;
  }

  /**
   * Inserts text on lines of its own at a position, in UTF-16 offsets, as
   * one local, undoable change, and puts the cursor after it.
   */
  insertOwnLines(text: string, at: number): void {
    const line = this.view.state.doc.lineAt(at);
    const insert = (at > line.from ? "\n" : "") + text + (at < line.to ? "\n" : "");
    this.view.dispatch({
      changes: { from: at, insert },
      selection: { anchor: at + insert.length - (at < line.to ? 1 : 0) },
      userEvent: "input",
    });
    this.view.focus();
  }

  /** Hands pasted or dropped files on; text is left to the editor. */
  private takeFiles(data: DataTransfer | null, at: number, event: Event): boolean {
    const files = Array.from(data?.files ?? []);
    if (files.length === 0) return false;
    event.preventDefault();
    this.options.onFiles(files, at);
    return true;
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
    const link = pos === null ? null : linkAt(view.state, pos);
    if (!link) return false;
    event.preventDefault();
    if ("url" in link) window.open(link.url, "_blank", "noopener");
    else this.options.onOpenFile(link.file, link.name);
    return true;
  }
}

const ATTACHMENT_URL = /^attachments\/([0-9a-f]{64})(?:\.[a-z0-9]{1,10})?$/;

/**
 * The link at a position: a bare URL, an autolink, or a Markdown link to the
 * web, to mail or to an attachment. Images are shown, not opened.
 */
function linkAt(state: EditorState, pos: number): NoteLink | null {
  const tree = syntaxTree(state);
  for (const side of [1, -1] as const) {
    for (let node: ReturnType<typeof tree.resolveInner> | null = tree.resolveInner(pos, side); node; node = node.parent) {
      if (node.name === "Link" || node.name === "Autolink") {
        const url = node.getChild("URL");
        if (!url) return null;
        const target = state.sliceDoc(url.from, url.to);
        const file = ATTACHMENT_URL.exec(target);
        if (file && node.name === "Link") return { file: file[1], name: /^\[(.*)\]/s.exec(state.sliceDoc(node.from, node.to))?.[1] ?? "file" };
        return webLink(target);
      }
      if (node.name === "Image") return null;
      if (node.name === "URL" && node.parent?.name !== "Link" && node.parent?.name !== "Image" && node.parent?.name !== "Autolink") {
        return webLink(state.sliceDoc(node.from, node.to));
      }
    }
  }
  return null;
}

function webLink(url: string): NoteLink | null {
  const safe = safeUrl(url);
  return safe ? { url: safe } : null;
}

/** Only web and mail links are opened. */
function safeUrl(url: string): string | null {
  const u = url.replace(/^<|>$/g, "");
  return /^(https?:|mailto:)/i.test(u) ? u : /^www\./i.test(u) ? `https://${u}` : null;
}

type SyntaxNode = ReturnType<typeof syntaxTree>["topNode"];

/** The digits of the longest number of a numbered list; 0 for other lists. */
function numberDigits(list: SyntaxNode | null | undefined): number {
  if (list?.name !== "OrderedList") return 0;
  let digits = 1;
  for (let item = list.firstChild; item; item = item.nextSibling) {
    const mark = item.firstChild;
    if (mark?.name === "ListMark") digits = Math.max(digits, mark.to - mark.from - 1);
  }
  return digits;
}

/** Where a line's marker ends, with the spaces after it: an offset in the line. */
function markerEnd(line: string, markEnd: number): number {
  let end = markEnd;
  while (end < line.length && (line[end] === " " || line[end] === "\t")) end++;
  return end;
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
      if (node.name === "ListMark") {
        const line = doc.lineAt(node.from);
        // A marker after other syntax, as in a quote, stays in the line.
        if (line.text.slice(0, node.from - line.from).trim() !== "") return;
        const next = node.node.nextSibling;
        const checkbox = next?.name === "Task" ? next.firstChild : null;
        const task = checkbox?.name === "TaskMarker" && doc.lineAt(checkbox.from).number === line.number;
        let depth = 0;
        for (let p = node.node.parent; p; p = p.parent) if (p.name === "BulletList" || p.name === "OrderedList") depth++;
        const digits = numberDigits(node.node.parent?.parent);
        lines.push(listLine(depth, digits, task).range(line.from));
        if (node.from > line.from) marks.push(listIndent.range(line.from, node.from));
        marks.push((digits > 0 ? listNumber : listMarker).range(node.from, markerEnd(line.text, (task ? checkbox!.to : node.to) - line.from) + line.from));
        return;
      }
      const heading = /^(?:ATXHeading|SetextHeading)(\d)$/.exec(node.name);
      const deco = heading ? headings[Number(heading[1]) - 1] : node.name === "FencedCode" || node.name === "CodeBlock" ? codeLine : node.name === "Blockquote" ? quoteLine : null;
      if (!deco) return;
      const mark = heading ? node.node.firstChild : null;
      const line = doc.lineAt(node.from);
      if (mark?.name === "HeaderMark" && line.text.slice(0, mark.from - line.from).trim() === "") {
        marks.push(headingMarker.range(line.from, markerEnd(line.text, mark.to - line.from) + line.from));
      }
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
  for (const m of text.matchAll(ATTACHMENT_TARGET)) marks.push(attachmentTarget.range(m.index + 1, m.index + m[0].length));

  const builder = new RangeSetBuilder<Decoration>();
  const all = [...lines, ...marks].sort((a, b) => a.from - b.from || a.value.startSide - b.value.startSide);
  for (const r of all) builder.add(r.from, r.to, r.value);
  return builder.finish();
}
