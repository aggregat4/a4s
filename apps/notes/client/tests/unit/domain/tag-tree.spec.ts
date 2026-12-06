import test from "node:test";
import assert from "node:assert/strict";
import { ancestors, hasTag, tagTree, type TagNode } from "../../../src/domain/tag-tree.js";
import { derive, DERIVATION_VERSION } from "../../../src/domain/derive.js";
import type { NoteRow } from "../../../src/storage/note-store.js";

function row(noteId: string, text: string, extra: Partial<NoteRow> = {}): NoteRow {
  const createdAt = "2026-11-24T08:12:00+01:00";
  return {
    noteId,
    text,
    ...derive(text),
    metadata: { createdAt, timeZone: "Europe/Brussels", device: "desktop", source: "typed", context: "all" },
    noteDate: null,
    filed: false,
    trashed: false,
    modifiedAt: createdAt,
    revision: 1,
    derivationVersion: DERIVATION_VERSION,
    ...extra,
  };
}

/** The tree as "path count" lines, indented by depth. */
function lines(nodes: TagNode[], depth = 0): string[] {
  return nodes.flatMap((n) => [`${"  ".repeat(depth)}${n.name} ${n.count}`, ...lines(n.children, depth + 1)]);
}

test("the tree counts the distinct notes in each tag and the tags below it", () => {
  const tree = tagTree([
    row("a", "Hose #house/garden #house/garden/tools"),
    row("b", "Roof #house/roof"),
    row("c", "Plain #house"),
    row("d", "Servers #sysadmin"),
    row("e", "Nothing here"),
  ]);
  assert.deepEqual(lines(tree), ["house 3", "  garden 1", "    tools 1", "  roof 1", "sysadmin 1"]);
  assert.equal(tree[0].children[0].path, "house/garden");
  assert.equal(tree[0].children[0].children[0].path, "house/garden/tools");
});

test("notes in Trash, and notes that do not exist yet, are left out", () => {
  const tree = tagTree([row("a", "#kept #gone"), row("b", "#gone", { trashed: true }), row("c", "#pending", { metadata: null })]);
  assert.deepEqual(lines(tree), ["gone 1", "kept 1"]);
});

test("names sort the same on every machine: accents next to their letters, numbers by value", () => {
  const tree = tagTree([row("a", "#zebra #äpfel #apfel #b #travel/2026 #travel/10 #travel/9")]);
  assert.deepEqual(lines(tree), ["apfel 1", "äpfel 1", "b 1", "travel 1", "  9 1", "  10 1", "  2026 1", "zebra 1"]);
});

test("a tag's ancestors run from the top, and a note has a tag when it carries it or one below it", () => {
  assert.deepEqual(ancestors("a/b/c"), ["a", "a/b"]);
  assert.deepEqual(ancestors("a"), []);
  assert.equal(hasTag({ tags: ["house/garden"] }, "house"), true);
  assert.equal(hasTag({ tags: ["household"] }, "house"), false);
});
