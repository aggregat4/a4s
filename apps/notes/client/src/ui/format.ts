/**
 * Date labels for notes. Note dates are RFC 3339 timestamps written in the
 * time zone they were captured in, and are shown in that zone (notes-spec
 * §9): the labels read the timestamp's own fields and never convert it to
 * the device's zone.
 */

const PARTS = /^(\d{4})-(\d{2})-(\d{2})(?:T(\d{2}):(\d{2}))?/;

/** The timestamp's wall-clock fields as a UTC date, to format with timeZone UTC. */
function wallClock(timestamp: string): Date {
  const m = PARTS.exec(timestamp);
  if (!m) return new Date(Number.NaN);
  return new Date(Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3]), Number(m[4] ?? 0), Number(m[5] ?? 0)));
}

function format(timestamp: string, options: Intl.DateTimeFormatOptions, locale?: string): string {
  return new Intl.DateTimeFormat(locale, { ...options, timeZone: "UTC" }).format(wallClock(timestamp));
}

/** Where a note was captured (notes-spec §4.3), as the note's footer says it. */
export function contextLabel(context: string): string {
  if (context.startsWith("tag:")) return `#${context.slice(4)}`;
  const labels: Record<string, string> = { all: "All notes", inbox: "Inbox", search: "a search", share: "sharing" };
  return labels[context] ?? context;
}

/** "November 2026". */
export function monthLabel(timestamp: string, locale?: string): string {
  return format(timestamp, { year: "numeric", month: "long" }, locale);
}

/** "Tuesday 3 November 2026". */
export function dayLabel(timestamp: string, locale?: string): string {
  return format(timestamp, { weekday: "long", year: "numeric", month: "long", day: "numeric" }, locale);
}

/** "3 Nov 2026". */
export function dateLabel(timestamp: string, locale?: string): string {
  return format(timestamp, { year: "numeric", month: "short", day: "numeric" }, locale);
}

/** "14:05", or "2:05 pm" where the locale uses a 12-hour clock. */
export function timeLabel(timestamp: string, locale?: string): string {
  return format(timestamp, { hour: "2-digit", minute: "2-digit" }, locale);
}

/** "Tue 3 Nov 2026, 14:05". */
export function dateTimeLabel(timestamp: string, locale?: string): string {
  return format(
    timestamp,
    { weekday: "short", year: "numeric", month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" },
    locale,
  );
}

/** A file size: "12 KB", "1.4 MB". */
export function sizeLabel(bytes: number): string {
  return bytes < 1024 * 1024 ? `${Math.max(1, Math.round(bytes / 1024))} KB` : `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}
