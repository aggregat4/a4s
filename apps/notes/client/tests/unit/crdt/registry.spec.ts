import test from "node:test";
import assert from "node:assert/strict";
import { Registry, type Metadata, type RegistryOperation, type RegistryState } from "../../../src/crdt/registry.js";
import { canonical, readFixtures, seededRandom } from "../helpers/fixtures.js";

type FixtureNote = { metadata: Metadata; noteDate: string | null; filed: boolean; trashed: boolean };

type Fixture = {
  name: string;
  replicas: { operations: RegistryOperation[] }[];
  expected: { notes: Record<string, FixtureNote>; purged: string[]; state?: RegistryState };
};

function view(r: Registry): { notes: Record<string, FixtureNote>; purged: string[] } {
  const notes: Record<string, FixtureNote> = {};
  for (const id of r.noteIds()) {
    const n = r.note(id)!;
    notes[id] = { metadata: n.metadata!, noteDate: n.noteDate.value, filed: n.filed.value, trashed: n.trashed.value };
  }
  return { notes, purged: Object.keys(r.exportState().purged) };
}

function assertRoundTrip(r: Registry): void {
  const json = JSON.stringify(r.exportState());
  const loaded = Registry.loadState("reloaded", JSON.parse(json) as RegistryState);
  assert.equal(JSON.stringify(loaded.exportState()), json);
  assert.equal(loaded.lamport(), r.lamport());
}

for (const { file, fixture: f } of readFixtures<Fixture>("registry-fixtures")) {
  test(`registry fixture ${file}`, () => {
    const states = f.replicas.map((replica) => {
      const r = new Registry("runner");
      for (const op of replica.operations) r.apply(op);
      const { state, ...expected } = f.expected;
      assert.deepEqual(canonical(view(r)), canonical(expected));
      if (state) assert.deepEqual(canonical(r.exportState()), canonical(state));
      assertRoundTrip(r);
      return JSON.stringify(r.exportState());
    });
    for (const s of states) assert.equal(s, states[0]);
  });
}

test("local operations get the session's actor and the next Lamport value", () => {
  const r = new Registry("a");
  const metadata: Metadata = { createdAt: "2026-11-25T09:14:03+01:00", timeZone: "UTC", device: "desktop", source: "typed", context: "all" };
  assert.deepEqual(r.local({ type: "createNote", noteId: "n1", metadata }), {
    type: "createNote",
    noteId: "n1",
    metadata,
    actorId: "a",
    lamport: 1,
  });
  assert.equal(r.local({ type: "setTrashed", noteId: "n1", trashed: true }).lamport, 2);
  assert.equal(r.note("n1")!.trashed.value, true);
  assert.equal(r.note("missing"), undefined);
});

for (let seed = 0; seed < 20; seed++) {
  test(`registry property: replicas converge (seed ${seed})`, () => {
    const rnd = seededRandom(seed + 100);
    const int = (n: number) => Math.floor(rnd() * n);
    let sessions = 3;
    const gens = [new Registry("s1"), new Registry("s2"), new Registry("s3")];
    const log: RegistryOperation[] = [];
    for (let k = 0; k < 120; k++) {
      const g = int(gens.length);
      if (rnd() < 0.1) gens[g] = Registry.loadState(`s${++sessions}`, gens[g].exportState());
      for (const op of log) if (rnd() < 0.3) gens[g].apply(op);
      const noteId = `n${int(5)}`;
      switch (int(4)) {
        case 0:
          log.push(gens[g].local({ type: "createNote", noteId, metadata: { createdAt: String(int(3)), timeZone: "UTC", device: "d", source: "typed", context: "all" } }));
          break;
        case 1:
          log.push(gens[g].local({ type: "setNoteDate", noteId, date: `2026-0${1 + int(9)}` }));
          break;
        case 2:
          log.push(gens[g].local({ type: "setFiled", noteId, filed: int(2) === 0 }));
          break;
        default:
          log.push(gens[g].local({ type: "setTrashed", noteId, trashed: int(2) === 0 }));
      }
    }
    const states = [0, 1, 2].map((i) => {
      const ops = [...log, ...log.filter(() => rnd() < 0.1)];
      for (let k = ops.length - 1; k > 0; k--) {
        const j = int(k + 1);
        [ops[k], ops[j]] = [ops[j], ops[k]];
      }
      const r = new Registry(`replica-${i}`);
      for (const op of ops) r.apply(op);
      return JSON.stringify(r.exportState());
    });
    for (const s of states) assert.equal(s, states[0]);
  });
}

for (let seed = 0; seed < 20; seed++) {
  test(`registry property: merging saved states equals applying every operation (seed ${seed})`, () => {
    const rnd = seededRandom(seed + 500);
    const int = (n: number) => Math.floor(rnd() * n);
    const writers = [new Registry("w1"), new Registry("w2")];
    const log: RegistryOperation[] = [];
    for (let k = 0; k < 80; k++) {
      const w = writers[int(2)];
      for (const op of log) if (rnd() < 0.2) w.apply(op);
      const noteId = `n${int(5)}`;
      switch (int(4)) {
        case 0:
          log.push(w.local({ type: "createNote", noteId, metadata: { createdAt: String(int(3)), timeZone: "UTC", device: "d", source: "typed", context: "all" } }));
          break;
        case 1:
          log.push(w.local({ type: "setNoteDate", noteId, date: rnd() < 0.3 ? null : `2026-0${1 + int(9)}` }));
          break;
        case 2:
          log.push(w.local({ type: "setFiled", noteId, filed: int(2) === 0 }));
          break;
        default:
          log.push(w.local({ type: "setTrashed", noteId, trashed: int(2) === 0 }));
      }
    }
    const all = new Registry("all");
    for (const op of log) all.apply(op);
    // Two replicas with overlapping parts of the log, merged both ways.
    const a = new Registry("a");
    const b = new Registry("b");
    for (const op of log) {
      const r = rnd();
      if (r < 0.6) a.apply(op);
      if (r > 0.4) b.apply(op);
    }
    const bState = b.exportState();
    b.mergeState(a.exportState());
    a.mergeState(bState);
    a.mergeState(bState);
    const expected = JSON.stringify(all.exportState());
    assert.equal(JSON.stringify(a.exportState()), expected);
    assert.equal(JSON.stringify(b.exportState()), expected);
  });
}

test("a merged purge removes the note, unless the note was restored after it", () => {
  const metadata: Metadata = { createdAt: "2026-11-25T09:14:03+01:00", timeZone: "UTC", device: "desktop", source: "typed", context: "all" };
  const a = new Registry("a");
  a.local({ type: "createNote", noteId: "n1", metadata });
  const b = Registry.loadState("b", a.exportState());
  b.local({ type: "purgeNote", noteId: "n1" });
  a.mergeState(b.exportState());
  assert.equal(a.note("n1"), undefined);
  assert.equal(a.isPurged("n1"), true);

  const c = Registry.loadState("c", b.exportState());
  c.local({ type: "restoreNote", noteId: "n1", purgedAtServerSeq: 1, metadata, state: { format: 1, lamport: 0, actors: [], runs: [], deletedIds: [], pending: [] } });
  a.mergeState(c.exportState());
  assert.equal(a.isPurged("n1"), false);
  assert.equal(a.note("n1")!.trashed.value, true);
});
