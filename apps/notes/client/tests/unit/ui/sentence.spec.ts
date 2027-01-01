import { test } from "node:test";
import assert from "node:assert/strict";
import { sentenceAt } from "../../../src/ui/editor/sentence.js";

const at = (paragraph: string, position: number) => {
  const { from, to } = sentenceAt(paragraph, position);
  return paragraph.slice(from, to);
};

test("a position is in the sentence around it", () => {
  const text = "One wheel. Is it round? Spin it.";
  assert.equal(at(text, 0), "One wheel. ");
  assert.equal(at(text, 15), "Is it round? ");
  assert.equal(at(text, text.length), "Spin it.");
});

test("between two sentences, a position is in the one that starts there", () => {
  assert.equal(at("One wheel. Is it round?", 11), "Is it round?");
  // Nothing is written after it yet.
  assert.equal(at("One wheel. ", 11), "One wheel. ");
});

test("a sentence goes on over the lines of its paragraph", () => {
  assert.equal(at("A quarter turn,\nthen spin. Again.", 3), "A quarter turn,\nthen spin. ");
});

test("an empty paragraph has an empty sentence", () => {
  assert.deepEqual(sentenceAt("", 0), { from: 0, to: 0 });
});
