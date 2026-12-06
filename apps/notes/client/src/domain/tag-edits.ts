/**
 * Adding and removing tags from the UI as ordinary text edits
 * (notes-spec §4.2, "Tag line"). Offsets are in code points. Pure logic.
 */

import { normalizeTag, openFence, tagOccurrences } from "./derive.js";

/** Replace the code points [from, to) with `insert`. */
export type TextEdit = { from: number; to: number; insert: string };

/**
 * Normalizes a tag typed by the user: without "#", lowercased and
 * NFC-normalized, without a trailing "/". Returns null when it is not a tag.
 */
export function cleanTag(input: string): string | null {
  const raw = input.trim().replace(/^#/, "").replace(/\/+$/, "");
  const found = tagOccurrences(`#${raw}`);
  if (found.length !== 1 || found[0].end !== Array.from(raw).length + 1) return null;
  return found[0].tag;
}

/** Whether a line holds only tags and whitespace, and at least one tag. */
function isTagLine(line: string): boolean {
  const tags = tagOccurrences(line);
  if (tags.length === 0) return false;
  const chars = Array.from(line);
  let rest = "";
  let at = 0;
  for (const t of tags) {
    rest += chars.slice(at, t.start).join("");
    at = t.end;
  }
  rest += chars.slice(at).join("");
  return rest.trim() === "";
}

/**
 * The edit that adds a tag: ` #tag` at the end of the last line if it is a
 * tag line, else a new tag line at the end. A note that ends inside a fenced
 * code block has the block closed first, which leaves the code as it shows:
 * the block ran to the end. Null when the note has the tag.
 */
export function addTagEdit(text: string, tag: string): TextEdit | null {
  const t = normalizeTag(tag.replace(/^#/, ""));
  if (tagOccurrences(text).some((o) => o.tag === t)) return null;
  const chars = Array.from(text);
  const total = chars.length;
  const fence = openFence(text);
  if (fence !== null) {
    const before = chars[total - 1] === "\n" ? "" : "\n";
    return { from: total, to: total, insert: `${before}${fence}\n#${t}` };
  }
  // The last line that is not empty, and where it ends.
  let end = chars.length;
  while (end > 0 && /\s/.test(chars[end - 1])) end--;
  const lineStart = chars.lastIndexOf("\n", end - 1) + 1;
  const lastLine = chars.slice(lineStart, end).join("");
  if (end > 0 && isTagLine(lastLine)) return { from: end, to: end, insert: ` #${t}` };
  if (total === 0) return { from: 0, to: 0, insert: `#${t}` };
  return { from: total, to: total, insert: chars[total - 1] === "\n" ? `#${t}` : `\n#${t}` };
}

/**
 * The edits that remove every occurrence of a tag, last first so each
 * applies to the text the previous one left. A space before an occurrence
 * goes with it, and a tag line left empty is removed with its line break.
 */
export function removeTagEdits(text: string, tag: string): TextEdit[] {
  const t = normalizeTag(tag.replace(/^#/, ""));
  const chars = Array.from(text);
  const occurrences = tagOccurrences(text).filter((o) => o.tag === t);
  const edits: TextEdit[] = [];
  for (const o of occurrences.reverse()) {
    let from = o.start;
    let to = o.end;
    const isBlank = (c: string | undefined) => c === " " || c === "\t";
    // One space goes with the tag: the one before it, or else the one after.
    if (isBlank(chars[from - 1])) from--;
    else if (isBlank(chars[to])) to++;
    const lineStart = chars.lastIndexOf("\n", o.start - 1) + 1;
    let lineEnd = chars.indexOf("\n", o.end);
    if (lineEnd === -1) lineEnd = chars.length;
    const rest = chars.slice(lineStart, from).join("") + chars.slice(to, lineEnd).join("");
    if (rest.trim() === "") {
      // The line held only this tag: remove the whole line.
      from = lineStart;
      to = lineEnd < chars.length ? lineEnd + 1 : lineEnd;
      if (to === chars.length && from > 0) from--;
    }
    edits.push({ from, to, insert: "" });
    chars.splice(from, to - from);
  }
  return edits;
}

/**
 * What renaming `from` to `to` makes of a tag: `to` for `from` itself, the
 * same path under `to` for a tag below it, and null for any other tag.
 */
export function renamedTag(tag: string, from: string, to: string): string | null {
  if (tag === from) return to;
  return tag.startsWith(`${from}/`) ? to + tag.slice(from.length) : null;
}

/**
 * The edits that rename a tag and the tags below it (notes-spec §4.2): each
 * occurrence's token is written again, normalized, under its new name. Last
 * first, as removeTagEdits gives them.
 */
export function renameTagEdits(text: string, from: string, to: string): TextEdit[] {
  const edits: TextEdit[] = [];
  for (const o of tagOccurrences(text)) {
    const renamed = renamedTag(o.tag, from, to);
    if (renamed !== null) edits.push({ from: o.start, to: o.end, insert: `#${renamed}` });
  }
  return edits.reverse();
}
