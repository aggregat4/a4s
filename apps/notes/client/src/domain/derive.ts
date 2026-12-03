/**
 * Values derived from a note's text: title, tags and word count
 * (notes-spec §4.1, §4.2, §5.4). The Go server implements the same rules;
 * both pass apps/notes/specs/derive-fixtures. Pure logic.
 */

/** Changes whenever a rule changes, so older stored results are derived again. */
export const DERIVATION_VERSION = 1;

export type Derived = { title: string; tags: string[]; wordCount: number };

const LETTER = /^\p{L}$/u;
const TAG_CHAR = /^[\p{L}\p{M}\p{N}_\-/]$/u;
const SPACE = /^[\p{Zs}\t\v\f\r]$/u;
const WORD_CHAR = /^[\p{L}\p{M}\p{N}]$/u;

function isSpace(c: string | undefined): boolean {
  return c !== undefined && SPACE.test(c);
}

export function derive(text: string): Derived {
  const lines = text.split("\n").map((l) => (l.endsWith("\r") ? l.slice(0, -1) : l));
  const tags: string[] = [];
  const seen = new Set<string>();
  for (const line of proseLines(lines)) {
    for (const tag of lineTags(line)) {
      if (!seen.has(tag)) {
        seen.add(tag);
        tags.push(tag);
      }
    }
  }
  return { title: title(lines), tags, wordCount: wordCount(text) };
}

function title(lines: string[]): string {
  for (const line of lines) {
    const t = trimSpace(stripHeading(line));
    if (t !== "") return t;
  }
  return "";
}

function stripHeading(line: string): string {
  let rest = line;
  for (let i = 0; i < 3 && rest.startsWith(" "); i++) rest = rest.slice(1);
  let n = 0;
  while (n < rest.length && rest[n] === "#") n++;
  if (n === 0 || n > 6) return line;
  if (n === rest.length) return "";
  const next = Array.from(rest.slice(n))[0];
  return isSpace(next) ? rest.slice(n) : line;
}

function trimSpace(s: string): string {
  const chars = Array.from(s);
  let start = 0;
  let end = chars.length;
  while (start < end && (isSpace(chars[start]) || chars[start] === "\n")) start++;
  while (end > start && (isSpace(chars[end - 1]) || chars[end - 1] === "\n")) end--;
  return chars.slice(start, end).join("");
}

/** Lines outside fenced code blocks, with code spans blanked. */
function proseLines(lines: string[]): string[] {
  const out: string[] = [];
  let fence = "";
  let fenceLen = 0;
  for (const line of lines) {
    const marker = fenceMarker(line);
    if (fence !== "") {
      if (marker && marker.ch === fence && marker.n >= fenceLen && trimSpace(marker.info) === "") fence = "";
      continue;
    }
    if (marker && (marker.ch === "~" || !marker.info.includes("`"))) {
      fence = marker.ch;
      fenceLen = marker.n;
      continue;
    }
    out.push(blankCodeSpans(line));
  }
  return out;
}

function fenceMarker(line: string): { ch: string; n: number; info: string } | null {
  let rest = line;
  for (let i = 0; i < 3 && rest.startsWith(" "); i++) rest = rest.slice(1);
  const ch = rest[0];
  if (ch !== "`" && ch !== "~") return null;
  let n = 0;
  while (n < rest.length && rest[n] === ch) n++;
  return n < 3 ? null : { ch, n, info: rest.slice(n) };
}

function blankCodeSpans(line: string): string {
  const chars = Array.from(line);
  const runAt = (i: number): number => {
    let n = 0;
    while (chars[i + n] === "`") n++;
    return n;
  };
  for (let i = 0; i < chars.length; ) {
    const n = runAt(i);
    if (n === 0) {
      i++;
      continue;
    }
    let end = -1;
    for (let j = i + n; j < chars.length; ) {
      const m = runAt(j);
      if (m === 0) {
        j++;
        continue;
      }
      if (m === n) {
        end = j + m;
        break;
      }
      j += m;
    }
    if (end < 0) {
      i += n;
      continue;
    }
    for (let k = i; k < end; k++) chars[k] = " ";
    i = end;
  }
  return chars.join("");
}

function lineTags(line: string): string[] {
  const chars = Array.from(line);
  const tags: string[] = [];
  for (let i = 0; i < chars.length; i++) {
    if (chars[i] !== "#" || (i > 0 && !isSpace(chars[i - 1]))) continue;
    if (i + 1 >= chars.length || !LETTER.test(chars[i + 1])) continue;
    let j = i + 1;
    while (j < chars.length && TAG_CHAR.test(chars[j])) j++;
    const tag = chars
      .slice(i + 1, j)
      .join("")
      .replace(/\/+$/, "");
    i = j - 1;
    if (isHexColour(tag)) continue;
    tags.push(normalizeTag(tag));
  }
  return tags;
}

/** Lowercases per code point with the simple case mapping, then applies NFC. */
export function normalizeTag(tag: string): string {
  return Array.from(tag, lowerCodePoint).join("").normalize("NFC");
}

function lowerCodePoint(c: string): string {
  // JavaScript applies full case mapping; U+0130 is the one letter whose full
  // lowercase differs from its simple one (it adds a combining dot).
  return c === "İ" ? "i" : c.toLowerCase();
}

function isHexColour(s: string): boolean {
  if (s.length !== 3 && s.length !== 6 && s.length !== 8) return false;
  return /^[0-9a-fA-F]+$/.test(s) && /[0-9]/.test(s);
}

function wordCount(text: string): number {
  let n = 0;
  let inWord = false;
  for (const c of text) {
    const w = WORD_CHAR.test(c);
    if (w && !inWord) n++;
    inWord = w;
  }
  return n;
}
