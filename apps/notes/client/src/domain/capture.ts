/** Capture metadata recorded when a note is created (notes-spec §4.3). */

import type { Metadata } from "../crdt/registry.js";
import { localTimestamp } from "../shared/time.js";

/** A first guess at the device label, until the user sets one. */
export function guessDevice(userAgent: string, maxTouchPoints: number): string {
  if (/iPad|Tablet/.test(userAgent) || (/Macintosh/.test(userAgent) && maxTouchPoints > 1)) return "tablet";
  if (/Mobi|Android|iPhone/.test(userAgent)) return "phone";
  return "desktop";
}

export function captureMetadata(options: { now: Date; device: string; context: string; source?: Metadata["source"] }): Metadata {
  return {
    createdAt: localTimestamp(options.now),
    timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone,
    device: options.device,
    source: options.source ?? "typed",
    context: options.context,
  };
}

/**
 * The text of a note made from a share (notes-spec §8): its title, its
 * text, and its URL unless the text has it already, each on a line of its
 * own, then the lines `more` gives, such as the shared images' embeds.
 * Apps often send the same words as title and text, or the URL in the text.
 */
export function sharedText(share: { title: string; text: string; url: string }, more: string[] = []): string {
  const title = share.title.trim();
  const text = share.text.trim();
  const url = share.url.trim();
  const lines: string[] = [];
  if (title !== "" && !text.startsWith(title)) lines.push(title);
  if (text !== "") lines.push(text);
  if (url !== "" && !text.includes(url)) lines.push(url);
  return [...lines, ...more].join("\n");
}
