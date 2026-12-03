import { readdirSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

// Compiled tests live in dist/tests/unit/helpers; the shared fixtures in
// apps/notes/specs.
const specs = fileURLToPath(new URL("../../../../../specs/", import.meta.url));

/** Reads every JSON fixture in a directory of apps/notes/specs. */
export function readFixtures<T>(dir: string): { file: string; fixture: T }[] {
  const files = readdirSync(specs + dir)
    .filter((f) => f.endsWith(".json"))
    .sort();
  if (files.length === 0) throw new Error(`no fixtures in ${dir}`);
  return files.map((file) => ({ file, fixture: JSON.parse(readFileSync(`${specs}${dir}/${file}`, "utf8")) as T }));
}

/** mulberry32: a small seeded random number generator in [0, 1). */
export function seededRandom(seed: number): () => number {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

/** Sorts object keys recursively, so JSON from Go and TypeScript compares equal. */
export function canonical(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(canonical);
  if (value && typeof value === "object") {
    return Object.fromEntries(
      Object.keys(value)
        .sort()
        .map((k) => [k, canonical((value as Record<string, unknown>)[k])]),
    );
  }
  return value;
}
