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
