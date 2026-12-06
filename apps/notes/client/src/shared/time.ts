/** An RFC 3339 timestamp in the local time zone, with its UTC offset. */
export function localTimestamp(d: Date): string {
  const pad = (n: number, w = 2) => String(Math.abs(n)).padStart(w, "0");
  const offset = -d.getTimezoneOffset();
  const sign = offset >= 0 ? "+" : "-";
  return (
    `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}` +
    `T${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}` +
    `${sign}${pad(Math.trunc(offset / 60))}:${pad(offset % 60)}`
  );
}

/** The UTC offset of an IANA time zone at an instant, in minutes. */
function zoneOffsetMinutes(instant: number, timeZone: string): number {
  const parts = new Intl.DateTimeFormat("en-US", {
    timeZone,
    hourCycle: "h23",
    year: "numeric",
    month: "numeric",
    day: "numeric",
    hour: "numeric",
    minute: "numeric",
    second: "numeric",
  }).formatToParts(instant);
  const n = (type: string) => Number(parts.find((p) => p.type === type)!.value);
  const wall = Date.UTC(n("year"), n("month") - 1, n("day"), n("hour"), n("minute"), n("second"));
  return Math.round((wall - Math.floor(instant / 1000) * 1000) / 60_000);
}

/** An RFC 3339 timestamp of an instant in an IANA time zone, with its UTC offset. */
export function zonedTimestamp(instant: number, timeZone: string): string {
  const offset = zoneOffsetMinutes(instant, timeZone);
  const wall = new Date(instant + offset * 60_000);
  const pad = (n: number) => String(Math.abs(n)).padStart(2, "0");
  return (
    `${wall.getUTCFullYear()}-${pad(wall.getUTCMonth() + 1)}-${pad(wall.getUTCDate())}` +
    `T${pad(wall.getUTCHours())}:${pad(wall.getUTCMinutes())}:${pad(wall.getUTCSeconds())}` +
    `${offset >= 0 ? "+" : "-"}${pad(Math.trunc(offset / 60))}:${pad(offset % 60)}`
  );
}

/**
 * The instant of a wall-clock time in an IANA time zone. A time skipped by
 * a daylight saving change moves forward by the change.
 */
export function zonedInstant(
  wall: { year: number; month: number; day: number; hour: number; minute: number; second: number },
  timeZone: string,
): number {
  const asUtc = Date.UTC(wall.year, wall.month - 1, wall.day, wall.hour, wall.minute, wall.second);
  const first = asUtc - zoneOffsetMinutes(asUtc, timeZone) * 60_000;
  return asUtc - zoneOffsetMinutes(first, timeZone) * 60_000;
}

/**
 * A timestamp moved to another calendar day (`YYYY-MM-DD`): the same
 * wall-clock time on that day in `timeZone`, with the offset the zone has
 * then. An unknown zone keeps the timestamp's own offset.
 */
export function onDay(timestamp: string, day: string, timeZone: string): string {
  const [year, month, date] = day.split("-").map(Number);
  const time = /T(\d{2}):(\d{2}):(\d{2})/.exec(timestamp);
  const wall = { year, month, day: date, hour: Number(time?.[1] ?? 12), minute: Number(time?.[2] ?? 0), second: Number(time?.[3] ?? 0) };
  try {
    return zonedTimestamp(zonedInstant(wall, timeZone), timeZone);
  } catch {
    return day + timestamp.slice(10);
  }
}
