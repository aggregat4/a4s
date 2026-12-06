const BASE62 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz";
const CROCKFORD = "0123456789ABCDEFGHJKMNPQRSTVWXYZ";

/**
 * A fresh actor id for one app session: 12 random base62 characters, about
 * 71 bits (notes-spec §4.6). Never stored or reused for new operations.
 */
export function newActorId(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(12));
  let id = "";
  for (const b of bytes) {
    // 248 is the largest multiple of 62 below 256; redraw above it so every
    // character is equally likely.
    let v = b;
    while (v >= 248) v = crypto.getRandomValues(new Uint8Array(1))[0];
    id += BASE62[v % 62];
  }
  return id;
}

/** A ULID: 48 bits of milliseconds and 80 random bits, Crockford base32. */
export function newNoteId(now: number = Date.now()): string {
  let time = "";
  let t = now;
  for (let i = 0; i < 10; i++) {
    time = CROCKFORD[t % 32] + time;
    t = Math.floor(t / 32);
  }
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  let random = "";
  for (const b of bytes) random += CROCKFORD[b % 32];
  return time + random;
}

/** When a note id was made, in milliseconds: the time a ULID starts with. */
export function noteIdTime(id: string): number {
  let t = 0;
  for (const c of id.slice(0, 10).toUpperCase()) t = t * 32 + Math.max(0, CROCKFORD.indexOf(c));
  return t;
}
