import test from "node:test";
import assert from "node:assert/strict";
import { addTagEdit, cleanTag, removeTagEdits, type TextEdit } from "../../../src/domain/tag-edits.js";

function apply(text: string, edits: TextEdit[]): string {
  let chars = Array.from(text);
  for (const e of edits) chars = [...chars.slice(0, e.from), ...Array.from(e.insert), ...chars.slice(e.to)];
  return chars.join("");
}

const add = (text: string, tag: string) => {
  const e = addTagEdit(text, tag);
  return e ? apply(text, [e]) : text;
};

test("adding a tag appends to a tag line at the end, or adds one", () => {
  assert.equal(add("Title\nbody", "house"), "Title\nbody\n#house");
  assert.equal(add("Title\nbody\n", "house"), "Title\nbody\n#house");
  assert.equal(add("Title\n#a #b", "c"), "Title\n#a #b #c");
  assert.equal(add("Title\n#a\n\n", "c"), "Title\n#a #c\n\n");
  assert.equal(add("", "x"), "#x");
  assert.equal(add("Title #a", "a"), "Title #a");
  assert.equal(add("Größe 👍\n#a", "b"), "Größe 👍\n#a #b");
});

test("adding a tag to a note that ends inside a fenced code block closes the block first", () => {
  assert.equal(add("Title\n```\ncode", "a"), "Title\n```\ncode\n```\n#a");
  assert.equal(add("Title\n````sh\ncode\n```\n", "a"), "Title\n````sh\ncode\n```\n````\n#a");
  assert.equal(add("Title\n~~~\n#a", "a"), "Title\n~~~\n#a\n~~~\n#a");
  // A closed block is left alone.
  assert.equal(add("Title\n```\ncode\n```", "a"), "Title\n```\ncode\n```\n#a");
});

test("removing a tag removes every occurrence and empty tag lines", () => {
  assert.equal(apply("Title #a and #a\n#a #b", removeTagEdits("Title #a and #a\n#a #b", "a")), "Title and\n#b");
  assert.equal(apply("Title\nbody\n#a", removeTagEdits("Title\nbody\n#a", "a")), "Title\nbody");
  assert.equal(apply("Title\n#a\nmore", removeTagEdits("Title\n#a\nmore", "#A")), "Title\nmore");
  assert.equal(apply("`#a` #a/b", removeTagEdits("`#a` #a/b", "a")), "`#a` #a/b");
});

test("typed tags are cleaned or rejected", () => {
  assert.equal(cleanTag(" #House/Garden/ "), "house/garden");
  assert.equal(cleanTag("größe"), "größe");
  assert.equal(cleanTag("two words"), null);
  assert.equal(cleanTag("2026"), null);
  assert.equal(cleanTag(""), null);
});
