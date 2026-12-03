import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { fold, matchRanges, PREFIX_LIMIT, SearchIndex, tokenize } from "../../../src/domain/search.js";
import { derive } from "../../../src/domain/derive.js";

const fixtures = fileURLToPath(new URL("../../../../tests/unit/fixtures/", import.meta.url));
const samples = JSON.parse(readFileSync(fixtures + "sample-notes.json", "utf8")) as { id: string; text: string }[];
const quality = JSON.parse(readFileSync(fixtures + "search-quality.json", "utf8")) as { searches: { query: string; first: string }[] };

function indexOf(notes: { id: string; text: string }[]): SearchIndex {
  const index = new SearchIndex();
  for (const n of notes) {
    const d = derive(n.text);
    index.update({ id: n.id, title: d.title, tags: d.tags, text: n.text });
  }
  return index;
}

function ranked(index: SearchIndex, query: string): string[] {
  return [...index.score(tokenize(query))].sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : 1)).map(([id]) => id);
}

test("words are folded: case, ß and accents", () => {
  assert.equal(fold("Größe"), "grosse");
  assert.equal(fold("Mühlbürger"), "muhlburger");
  assert.equal(fold("Œuvre"), "oeuvre");
  assert.deepEqual(tokenize("Mühle, Café-Bar 2026"), ["muhle", "cafe", "bar", "2026"]);
});

test("match ranges cover the words a query word is a prefix of", () => {
  const text = "Hetzner servers and the Größe";
  assert.deepEqual(
    matchRanges(text, ["hetz", "gross"]).map(([a, b]) => text.slice(a, b)),
    ["Hetzner", "Größe"],
  );
});

for (const { query, first } of quality.searches) {
  test(`search quality: "${query}" ranks ${first} first`, () => {
    assert.equal(ranked(indexOf(samples), query)[0], first);
  });
}

test("all query words must match", () => {
  assert.deepEqual(ranked(indexOf(samples), "hetzner sourdough"), []);
});

test("updating and removing a note changes its postings", () => {
  const index = indexOf(samples);
  index.update({ id: "n05", title: "Rye bread", tags: [], text: "Rye bread" });
  assert.notEqual(ranked(index, "sourdough")[0], "n05");
  assert.equal(ranked(index, "rye")[0], "n05");
  index.remove("n05");
  assert.deepEqual(ranked(index, "rye"), []);
  assert.equal(index.size, samples.length - 1);
});

test("at 10,000 notes a keystroke stays within a frame and the expected notes stay first", () => {
  const copies = Math.ceil(10_000 / samples.length);
  const big: { id: string; text: string }[] = [];
  for (let c = 0; c < copies; c++) {
    for (const n of samples) big.push({ id: `${n.id}-${c}`, text: `${n.text}\nref${c}x${n.id}` });
  }
  const index = indexOf(big.slice(0, 10_000));
  const times: number[] = [];
  let omitted = 0;
  let prefixes = 0;
  for (const { query, first } of quality.searches) {
    for (let i = 1; i <= query.length; i++) {
      const t0 = performance.now();
      const scores = index.score(tokenize(query.slice(0, i)));
      times.push(performance.now() - t0);
      // A note containing a word with the prefix that the limit left out.
      const words = tokenize(query.slice(0, i));
      if (words.length === 1 && words[0].length <= 2) {
        prefixes++;
        const expected = big.filter((n) => tokenize(n.text).some((w) => w.startsWith(words[0]))).length;
        if (scores.size < Math.min(expected, 10_000)) omitted++;
      }
    }
    assert.equal(ranked(index, query)[0].split("-")[0], first, query);
  }
  times.sort((a, b) => a - b);
  const p95 = times[Math.floor(times.length * 0.95)];
  console.log(`# 10,000 notes: p95 ${p95.toFixed(2)} ms per keystroke; the ${PREFIX_LIMIT}-word limit left out notes for ${omitted} of ${prefixes} one- and two-letter prefixes`);
  assert.ok(p95 <= 16, `p95 ${p95} ms`);
});
