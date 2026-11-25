import test from "node:test";
import assert from "node:assert/strict";
import * as fc from "fast-check";
import { TaskListCRDT } from "../../../src/domain/crdt/task-list-crdt.js";
import { ListsCRDT } from "../../../src/domain/crdt/lists-crdt.js";
import { mergeListStates, mergeRegistryStates } from "../../../src/domain/crdt/state-merge.js";
import type { TaskListOperation } from "../../../src/types/crdt.js";

// Two tabs start from the same saved list and change it, each in its own
// memory. Merging the states they save must show what a tab that applied both
// tabs' operations shows.

const ITEMS = ["task-1", "task-2", "task-3", "task-4"];

type Action =
  | { type: "text"; item: number; text: string }
  | { type: "toggle"; item: number }
  | { type: "move"; item: number; after: number }
  | { type: "remove"; item: number }
  | { type: "insert"; item: number }
  | { type: "rename"; title: string };

const action: fc.Arbitrary<Action> = fc.oneof(
  fc.record({ type: fc.constant("text" as const), item: fc.nat(3), text: fc.string({ maxLength: 3 }) }),
  fc.record({ type: fc.constant("toggle" as const), item: fc.nat(3) }),
  fc.record({ type: fc.constant("move" as const), item: fc.nat(3), after: fc.nat(3) }),
  fc.record({ type: fc.constant("remove" as const), item: fc.nat(3) }),
  fc.record({ type: fc.constant("insert" as const), item: fc.nat(3) }),
  fc.record({ type: fc.constant("rename" as const), title: fc.string({ maxLength: 3 }) })
);

function base() {
  const crdt = new TaskListCRDT({ actorId: "actor-base", title: "Inbox" });
  const ops: TaskListOperation[] = [];
  let after: string | null = null;
  for (const itemId of ITEMS.slice(0, 3)) {
    ops.push(crdt.generateInsert({ itemId, text: itemId, afterId: after }).op as TaskListOperation);
    after = itemId;
  }
  return ops;
}

function replica(actorId: string, ops: TaskListOperation[]) {
  const crdt = new TaskListCRDT({ actorId });
  ops.forEach((op) => crdt.applyOperation(op));
  return crdt;
}

/** Applies an action the way the UI would, if it can; returns its operation. */
function perform(crdt: TaskListCRDT, a: Action): TaskListOperation | null {
  const itemId = "item" in a ? ITEMS[a.item] : "";
  const exists = Boolean(itemId && crdt.getItem(itemId) && crdt.getItem(itemId)!.deletedAt == null);
  switch (a.type) {
    case "text":
      return exists ? (crdt.generateUpdate({ itemId, text: a.text }).op as TaskListOperation) : null;
    case "toggle":
      return exists ? (crdt.generateToggle(itemId).op as TaskListOperation) : null;
    case "move": {
      const afterId = ITEMS[a.after];
      if (!exists || afterId === itemId || !crdt.getItem(afterId)) return null;
      return crdt.generateMove({ itemId, afterId }).op as TaskListOperation;
    }
    case "remove":
      return exists ? (crdt.generateRemove(itemId).op as TaskListOperation) : null;
    case "insert": {
      // At the top, as "Add task" does.
      if (exists) return null;
      const beforeId = crdt.getSnapshot()[0]?.id ?? null;
      return crdt.generateInsert({ itemId, text: `new ${itemId}`, beforeId }).op as TaskListOperation;
    }
    case "rename":
      return crdt.generateRename(a.title).op as TaskListOperation;
  }
}

const visible = (crdt: TaskListCRDT) => ({
  title: crdt.title,
  items: crdt.getSnapshot().map((entry) => [entry.id, entry.text, entry.done]),
});

const loaded = (state: ReturnType<TaskListCRDT["exportState"]>) => {
  const crdt = new TaskListCRDT({ actorId: "actor-reader" });
  crdt.resetFromState(state);
  return crdt;
};

test("merged list states show what applying both tabs' operations shows", () => {
  fc.assert(
    fc.property(fc.array(action, { maxLength: 8 }), fc.array(action, { maxLength: 8 }), (forA, forB) => {
      const shared = base();
      const a = replica("actor-a", shared);
      const b = replica("actor-b", shared);
      const opsA = forA.map((x) => perform(a, x)).filter((op): op is TaskListOperation => op != null);
      const opsB = forB.map((x) => perform(b, x)).filter((op): op is TaskListOperation => op != null);

      const both = replica("actor-c", [...shared, ...opsA, ...opsB]);
      const ab = loaded(mergeListStates(a.exportState(), b.exportState()));
      const ba = loaded(mergeListStates(b.exportState(), a.exportState()));
      assert.deepEqual(visible(ab).items, visible(both).items);
      assert.deepEqual(visible(ba).items, visible(both).items);
      // Merging again changes nothing.
      const again = loaded(mergeListStates(ab.exportState(), b.exportState()));
      assert.deepEqual(visible(again).items, visible(both).items);
    }),
    { numRuns: 500 }
  );
});

test("the merged title is the one renamed last", () => {
  const a = new TaskListCRDT({ actorId: "actor-a", title: "Inbox" });
  const b = new TaskListCRDT({ actorId: "actor-b", title: "Inbox" });
  a.generateRename("First");
  b.generateRename("Second");
  b.generateRename("Third");
  assert.equal(mergeListStates(a.exportState(), b.exportState()).title, "Third");
  assert.equal(mergeListStates(b.exportState(), a.exportState()).title, "Third");
});

test("merged registry states keep the lists of both", () => {
  const a = new ListsCRDT({ actorId: "actor-a" });
  const b = new ListsCRDT({ actorId: "actor-b" });
  a.generateCreate({ listId: "list-a", title: "From A" });
  b.generateCreate({ listId: "list-b", title: "From B" });
  const merged = new ListsCRDT({ actorId: "actor-reader" });
  merged.resetFromState(mergeRegistryStates(a.exportState(), b.exportState()));
  assert.deepEqual(
    merged.getVisibleLists().map((entry) => entry.id).sort(),
    ["list-a", "list-b"]
  );
});

test("a state merges into no saved state as it is", () => {
  const list = new TaskListCRDT({ actorId: "actor-a", title: "Inbox" });
  list.generateInsert({ itemId: "task-1", text: "Milk" });
  assert.deepEqual(mergeListStates(null, list.exportState()), list.exportState());
});
