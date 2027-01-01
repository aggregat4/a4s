let segmenter: Intl.Segmenter | undefined;

/**
 * The sentence of a paragraph that a position is in, in UTF-16 offsets. The
 * space after a sentence belongs to it, so the next one starts with its first
 * letter. Lines of a paragraph are one text: a sentence goes on over them.
 */
export function sentenceAt(paragraph: string, position: number): { from: number; to: number } {
  segmenter ??= new Intl.Segmenter(undefined, { granularity: "sentence" });
  let last = { from: 0, to: paragraph.length };
  for (const { index, segment } of segmenter.segment(paragraph.replaceAll("\n", " "))) {
    last = { from: index, to: index + segment.length };
    if (position < last.to) break;
  }
  return last;
}
