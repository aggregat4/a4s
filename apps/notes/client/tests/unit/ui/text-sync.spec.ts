import { test } from "node:test";
import assert from "node:assert/strict";
import { diff, toCodePoints, toUtf16 } from "../../../src/ui/editor/text-sync.js";
import { seededRandom } from "../helpers/fixtures.js";

test("offsets convert between UTF-16 and code points", () => {
  const text = "a👍b😀c";
  assert.equal(toCodePoints(text, 0), 0);
  assert.equal(toCodePoints(text, 1), 1);
  assert.equal(toCodePoints(text, 3), 2);
  assert.equal(toCodePoints(text, text.length), 5);
  assert.equal(toUtf16(text, 2), 3);
  assert.equal(toUtf16(text, 5), text.length);
  assert.equal(toUtf16(text, 9), text.length);
});

test("a diff is one replacement that never splits a surrogate pair", () => {
  assert.equal(diff("same", "same"), null);
  assert.deepEqual(diff("hello world", "hello brave world"), { from: 6, to: 6, insert: "brave " });
  assert.deepEqual(diff("abc", "ac"), { from: 1, to: 2, insert: "" });
  // 👍 (D83D DC4D) and 👎 (D83D DC4E) share their high surrogate.
  assert.deepEqual(diff("x👍y", "x👎y"), { from: 1, to: 3, insert: "👎" });
  // 😀 (D83D DE00) and 🙀 (D83D DE40) also differ only in the low half.
  assert.deepEqual(diff("😀", "🙀"), { from: 0, to: 2, insert: "🙀" });
});

test("applying a diff gives the new text, for random texts", () => {
  const random = seededRandom(7);
  const alphabet = ["a", "b", " ", "\n", "é", "👍", "👎", "😀"];
  const make = () => Array.from({ length: Math.floor(random() * 12) }, () => alphabet[Math.floor(random() * alphabet.length)]).join("");
  for (let i = 0; i < 2000; i++) {
    const before = make();
    const after = make();
    const d = diff(before, after);
    const result = d === null ? before : before.slice(0, d.from) + d.insert + before.slice(d.to);
    assert.equal(result, after);
    if (d) {
      // Both ends are code point boundaries of the old text.
      assert.equal(toUtf16(before, toCodePoints(before, d.from)), d.from);
      assert.equal(toUtf16(before, toCodePoints(before, d.to)), d.to);
    }
  }
});
