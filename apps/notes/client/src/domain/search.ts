/**
 * Full-text search (notes-spec §6): a small inverted index with BM25 over
 * title, tags and body, prefix matching for search-as-you-type, and a boost
 * for notes modified or opened recently. Pure logic; the interface (build,
 * update a note, remove a note, query) lets the engine be replaced.
 */

export type SearchDocument = { id: string; title: string; tags: string[]; text: string };

const WORD = /[\p{L}\p{N}]+/gu;
const FOLD: Record<string, string> = { ß: "ss", æ: "ae", ø: "o", œ: "oe", ł: "l", đ: "d", þ: "th" };
const FIELD_WEIGHT = { title: 3, tags: 2, body: 1 };
const K1 = 1.2;
const B = 0.75;
/**
 * A query word expands to at most this many words of the vocabulary.
 * @internal Exported for its unit tests.
 */
export const PREFIX_LIMIT = 60;
const PREFIX_SCORE = 0.6;

/**
 * Lowercases a word and folds it: ß → ss and so on, then accents are removed.
 * @internal Exported for its unit tests.
 */
export function fold(word: string): string {
  return word
    .toLowerCase()
    .replace(/[ßæøœłđþ]/g, (c) => FOLD[c])
    .normalize("NFKD")
    .replace(/\p{M}/gu, "");
}

/** The folded words of a text. Text is NFC-normalized first, so a decomposed "ü" is one word. */
export function tokenize(text: string): string[] {
  return (text.normalize("NFC").match(WORD) ?? []).map(fold).filter((w) => w !== "");
}

/**
 * The UTF-16 ranges of the words in `text` that a query word is a prefix of,
 * for highlighting. Works on the text as it is shown.
 */
export function matchRanges(text: string, terms: string[]): [number, number][] {
  if (terms.length === 0) return [];
  const out: [number, number][] = [];
  for (const m of text.matchAll(WORD)) {
    const w = fold(m[0].normalize("NFC"));
    if (terms.some((t) => w.startsWith(t))) out.push([m.index, m.index + m[0].length]);
  }
  return out;
}

type Postings = Map<string, number>;

export class SearchIndex {
  private readonly postings = new Map<string, Postings>();
  private readonly docTerms = new Map<string, Map<string, number>>();
  private readonly lengths = new Map<string, number>();
  private totalLength = 0;
  private vocabulary: string[] | null = null;

  /** Adds or replaces a note's words. */
  update(doc: SearchDocument): void {
    this.remove(doc.id);
    const terms = new Map<string, number>();
    let length = 0;
    const add = (text: string, weight: number) => {
      for (const t of tokenize(text)) {
        terms.set(t, (terms.get(t) ?? 0) + weight);
        length += weight;
      }
    };
    add(doc.title, FIELD_WEIGHT.title);
    add(doc.tags.join(" "), FIELD_WEIGHT.tags);
    add(doc.text, FIELD_WEIGHT.body);
    for (const [t, tf] of terms) {
      let p = this.postings.get(t);
      if (!p) {
        p = new Map();
        this.postings.set(t, p);
        this.vocabulary = null;
      }
      p.set(doc.id, tf);
    }
    this.docTerms.set(doc.id, terms);
    this.lengths.set(doc.id, Math.max(length, 1));
    this.totalLength += Math.max(length, 1);
  }

  remove(id: string): void {
    const terms = this.docTerms.get(id);
    if (!terms) return;
    for (const t of terms.keys()) {
      const p = this.postings.get(t)!;
      p.delete(id);
      if (p.size === 0) {
        this.postings.delete(t);
        this.vocabulary = null;
      }
    }
    this.docTerms.delete(id);
    this.totalLength -= this.lengths.get(id)!;
    this.lengths.delete(id);
  }

  get size(): number {
    return this.lengths.size;
  }

  /**
   * Scores the notes that match every query word (AND), each as a prefix: an
   * exact word scores 1, a longer word with that prefix 0.6.
   */
  score(terms: string[]): Map<string, number> {
    const n = this.lengths.size;
    const avg = this.totalLength / Math.max(n, 1);
    let scores: Map<string, number> | null = null;
    for (const term of terms) {
      const termScores = new Map<string, number>();
      for (const [word, weight] of this.expand(term)) {
        const p = this.postings.get(word)!;
        const idf = Math.log(1 + (n - p.size + 0.5) / (p.size + 0.5));
        for (const [id, tf] of p) {
          const s = (weight * idf * (tf * (K1 + 1))) / (tf + K1 * (1 - B + (B * this.lengths.get(id)!) / avg));
          termScores.set(id, Math.max(termScores.get(id) ?? 0, s));
        }
      }
      if (scores === null) {
        scores = termScores;
      } else {
        const next = new Map<string, number>();
        for (const [id, s] of scores) {
          const t = termScores.get(id);
          if (t !== undefined) next.set(id, s + t);
        }
        scores = next;
      }
      if (scores.size === 0) break;
    }
    return scores ?? new Map();
  }

  /**
   * The notes most like a text, for suggesting tags: the text's most
   * distinctive words (by tf·idf, at most `words` of them, each of 3 letters
   * or more), and for each note that has them the sum, over those words, of
   * the word's weight there times its idf, over the number of notes that
   * have it. Leaves out `exclude`.
   */
  similar(text: string, exclude: string, words = 8): Map<string, number> {
    const n = this.lengths.size;
    const counts = new Map<string, number>();
    for (const t of tokenize(text)) if (t.length > 2 && this.postings.has(t)) counts.set(t, (counts.get(t) ?? 0) + 1);
    const top = [...counts]
      .map(([t, c]) => [t, c * Math.log(n / this.postings.get(t)!.size)] as const)
      .filter(([, weight]) => weight > 0)
      .sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : 1))
      .slice(0, words);
    const scores = new Map<string, number>();
    for (const [t] of top) {
      const p = this.postings.get(t)!;
      const idf = Math.log(n / p.size);
      for (const [id, tf] of p) if (id !== exclude) scores.set(id, (scores.get(id) ?? 0) + (idf * tf) / p.size);
    }
    return scores;
  }

  /** The vocabulary words a query word matches, with their weight. */
  private expand(term: string): [string, number][] {
    this.vocabulary ??= [...this.postings.keys()].sort();
    const vocab = this.vocabulary;
    let lo = 0;
    let hi = vocab.length;
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      if (vocab[mid] < term) lo = mid + 1;
      else hi = mid;
    }
    const out: [string, number][] = [];
    for (let i = lo; i < vocab.length && vocab[i].startsWith(term) && out.length < PREFIX_LIMIT; i++) {
      out.push([vocab[i], vocab[i] === term ? 1 : PREFIX_SCORE]);
    }
    return out;
  }
}

/**
 * The recency boost of notes-spec §6: `1 + 0.25·e^(−d/180) + 0.35·e^(−o/14)`,
 * with d days since the note was modified and o days since it was opened on
 * this device.
 */
export function recencyBoost(daysSinceModified: number, daysSinceOpened: number): number {
  return 1 + 0.25 * Math.exp(-daysSinceModified / 180) + 0.35 * Math.exp(-daysSinceOpened / 14);
}
