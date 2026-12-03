import test from "node:test";
import assert from "node:assert/strict";
import { RgaDocument, ROOT_ID, operationId, type ElementId, type Operation, type RgaState } from "../../../src/crdt/rga.js";
import { canonical, readFixtures, seededRandom } from "../helpers/fixtures.js";

type Fixture = {
  name: string;
  description: string;
  replicas: { operations: Operation[] }[];
  expected: {
    text: string;
    elements?: { actorId: string; sequence: number; value: string; deleted: boolean }[];
    state?: RgaState;
  };
};

function expectedPending(f: Fixture): number {
  if (!f.name.includes("missing-dependency")) return 0;
  const m = /(\d+) pending ops?\b/.exec(f.description);
  assert.ok(m, `fixture ${f.name} must document its pending count`);
  return Number(m[1]);
}

/** Saves, loads through JSON and checks that nothing changed. */
function assertRoundTrip(doc: RgaDocument, actor: string): RgaDocument {
  const json = JSON.stringify(doc.exportState());
  const loaded = RgaDocument.loadState(actor, JSON.parse(json) as RgaState);
  assert.equal(loaded.visibleText(), doc.visibleText());
  assert.deepEqual(loaded.elements(), doc.elements());
  assert.equal(loaded.pendingCount(), doc.pendingCount());
  assert.equal(loaded.lamport(), doc.lamport());
  assert.deepEqual(canonical(loaded.exportState()), canonical(JSON.parse(json)));
  return loaded;
}

for (const { file, fixture: f } of readFixtures<Fixture>("rga-fixtures")) {
  test(`rga fixture ${file}`, () => {
    const docs = f.replicas.map((replica) => {
      const doc = new RgaDocument(`${f.name}-runner`);
      for (const op of replica.operations) doc.applyRemote(op);
      return doc;
    });
    for (const doc of docs) {
      assert.equal(doc.visibleText(), f.expected.text);
      assert.equal(doc.pendingCount(), expectedPending(f));
      assert.deepEqual(doc.elements(), docs[0].elements());
      if (f.expected.elements) {
        assert.deepEqual(
          doc.elements().map((e) => ({ actorId: e.id.actorId, sequence: e.id.sequence, value: e.value, deleted: e.deleted })),
          f.expected.elements,
        );
      }
      if (f.expected.state) assert.deepEqual(canonical(doc.exportState()), canonical(f.expected.state));
      assertRoundTrip(doc, `${f.name}-reloaded`);
    }
  });
}

test("local ops have the wire format of the spec", () => {
  const d = new RgaDocument("a");
  const ins = d.insert(ROOT_ID, "hé👍");
  assert.deepEqual(ins, { type: "insert", actorId: "a", sequenceStart: 1, text: "hé👍", lamport: 1 });
  const last = d.elementAtOffset(2)!;
  assert.deepEqual(last, { actorId: "a", sequence: 3 });
  const del = d.delete([{ actorId: "a", sequence: 2 }]);
  assert.deepEqual(del, { type: "delete", actorId: "a", sequence: 4, targets: [{ actorId: "a", sequence: 2 }], lamport: 2 });
  const next = d.insert(last, "!");
  assert.deepEqual(next.after, last);
  assert.equal(next.sequenceStart, 5);
  assert.equal(d.visibleText(), "h👍!");
  assert.equal(d.offsetOfElement({ actorId: "a", sequence: 2 }), null);
  assert.equal(d.offsetOfElement(last), 1);
  assert.equal(operationId(ins), "a:1");
  assert.equal(operationId(del), "a:4");
});

test("a reload keeps the Lamport value of a delete", () => {
  const d = new RgaDocument("a");
  d.insert(ROOT_ID, "ab");
  const del = d.delete([
    { actorId: "a", sequence: 1 },
    { actorId: "a", sequence: 2 },
  ]);
  const loaded = RgaDocument.loadState("a", d.exportState());
  const op = loaded.insert(ROOT_ID, "c");
  assert.ok(op.lamport > del.lamport);
  assert.equal(op.sequenceStart, 3);
});

test("typed text is saved as one run", () => {
  const d = new RgaDocument("a");
  let after: ElementId = ROOT_ID;
  for (const c of "hello world") {
    const op = d.insert(after, c);
    after = { actorId: "a", sequence: op.sequenceStart };
  }
  d.insert(ROOT_ID, "# ");
  const runs = d.exportState().runs;
  assert.equal(runs.length, 2);
  assert.equal(runs[1][4], "hello world");
  assert.equal(runs[1][6], 1);
});

test("loading rejects invalid states", () => {
  assert.throws(() => RgaDocument.loadState("r", { format: 2 } as unknown as RgaState));
  const base: RgaState = { format: 1, lamport: 0, actors: ["a"], runs: [], deletedIds: [], pending: [] };
  assert.throws(() => RgaDocument.loadState("r", { ...base, runs: [[1, 1, -1, 0, "x", 1, 0, 0]] }));
  assert.throws(() => RgaDocument.loadState("r", { ...base, runs: [[0, 1, -1, 0, "", 1, 0, 0]] }));
});

test("the saved state grows with the text, not with the sessions", () => {
  const sessions = 1000;
  let state = new RgaDocument("start").exportState();
  let text = "";
  for (let i = 0; i < sessions; i++) {
    const d = RgaDocument.loadState(`s${String(i).padStart(11, "0")}`, state);
    const n = Array.from(d.visibleText()).length;
    const word = `w${i % 10} `;
    d.insert(n > 0 ? d.elementAtOffset(n - 1)! : ROOT_ID, word);
    text += word;
    state = d.exportState();
  }
  assert.equal(state.actors.length, sessions);
  assert.equal(state.runs.length, sessions);
  assert.ok(JSON.stringify(state).length / sessions <= 60);
  assert.equal(RgaDocument.loadState("last", state).visibleText(), text);
});

const alphabet = Array.from("abcd ef\ngh👍🎉é中x");

for (let seed = 1; seed <= 20; seed++) {
  test(`rga property: replicas converge (seed ${seed})`, () => {
    const rnd = seededRandom(seed);
    const int = (n: number) => Math.floor(rnd() * n);
    let sessions = 0;
    const newActor = () => `session-${String(++sessions).padStart(3, "0")}`;
    const gens = [0, 1, 2].map(() => new RgaDocument(newActor()));
    const seen = [0, 0, 0];
    const log: Operation[] = [];
    while (log.length < 150) {
      const e = int(gens.length);
      if (rnd() < 0.08) gens[e] = RgaDocument.loadState(newActor(), gens[e].exportState());
      const g = gens[e];
      while (seen[e] < log.length && rnd() < 0.7) g.applyRemote(log[seen[e]++]);
      const visible = Array.from(g.visibleText()).length;
      if (visible === 0 || rnd() < 0.72) {
        const offset = int(visible + 1);
        const text = Array.from({ length: 1 + int(5) }, () => alphabet[int(alphabet.length)]).join("");
        log.push(g.insert(offset > 0 ? g.elementAtOffset(offset - 1)! : ROOT_ID, text));
      } else {
        const start = int(visible);
        const n = 1 + int(Math.min(4, visible - start));
        log.push(g.delete(Array.from({ length: n }, (_, k) => g.elementAtOffset(start + k)!)));
      }
    }
    const ids = new Set<string>();
    const clocks = new Set<string>();
    for (const op of log) {
      const clock = `${op.actorId}:${op.lamport}`;
      assert.ok(!ids.has(operationId(op)) && !clocks.has(clock), `op ${operationId(op)} reuses an id or clock`);
      ids.add(operationId(op));
      clocks.add(clock);
    }
    const replicas = [0, 1, 2].map((i) => {
      const ops: Operation[] = [];
      for (const op of log) {
        ops.push(op);
        const p = rnd();
        if (p < 0.1) ops.push(op);
        else if (p < 0.13) ops.push(op, op);
      }
      for (let k = ops.length - 1; k > 0; k--) {
        const j = int(k + 1);
        [ops[k], ops[j]] = [ops[j], ops[k]];
      }
      const r = new RgaDocument(`replica-${i}`);
      for (const op of ops) r.applyRemote(op);
      return r;
    });
    for (const [i, r] of replicas.entries()) {
      assert.equal(r.pendingCount(), 0);
      assert.equal(r.visibleText(), replicas[0].visibleText());
      assert.deepEqual(r.elements(), replicas[0].elements());
      assertRoundTrip(r, `reloaded-${i}`);
    }

    // Two replicas that each saw part of the ops end up the same as one that
    // saw all of them once one merges the other's state.
    const a = new RgaDocument("half-a");
    const b = new RgaDocument("half-b");
    for (const op of log) (rnd() < 0.5 ? a : b).applyRemote(op);
    a.mergeState(b.exportState());
    assert.equal(a.pendingCount(), 0);
    assert.equal(a.visibleText(), replicas[0].visibleText());
    assert.deepEqual(a.elements(), replicas[0].elements());
    const after = a.insert(ROOT_ID, "x");
    assert.equal(after.sequenceStart, 1);
    assert.ok(after.lamport > replicas[0].lamport());
  });
}

test("merging a state keeps the counters, so a later delete gets a fresh id", () => {
  const tab = new RgaDocument("tab");
  tab.insert(ROOT_ID, "abc");
  const first = tab.delete([{ actorId: "tab", sequence: 3 }]);
  const other = RgaDocument.loadState("other", tab.exportState());
  other.insert(ROOT_ID, ">");
  tab.mergeState(other.exportState());
  const second = tab.delete([{ actorId: "tab", sequence: 2 }]);
  assert.notEqual(operationId(second), operationId(first));
  assert.equal(tab.visibleText(), ">a");
});

test("merging an invalid state changes nothing", () => {
  const d = new RgaDocument("a");
  d.insert(ROOT_ID, "x");
  const bad: RgaState = { format: 1, lamport: 9, actors: ["b"], runs: [[0, 1, 0, 7, "y", 9, 0, 0]], deletedIds: [], pending: [] };
  assert.throws(() => d.mergeState(bad));
  assert.equal(d.visibleText(), "x");
  assert.equal(d.lamport(), 1);
});
