import "fake-indexeddb/auto";
import test from "node:test";
import assert from "node:assert/strict";
import { NoteStore, type OutboxEntry, type RemoteEntry } from "../../../src/storage/note-store.js";
import { Session } from "../../../src/app/session.js";
import { SyncEngine, type SyncStatus } from "../../../src/app/sync.js";
import { RgaDocument, ROOT_ID } from "../../../src/crdt/rga.js";
import { Registry, type Metadata } from "../../../src/crdt/registry.js";

let databases = 0;

const metadata: Metadata = {
  createdAt: "2026-11-25T09:14:03+01:00",
  timeZone: "Europe/Brussels",
  device: "phone",
  source: "typed",
  context: "all",
};

/**
 * The sync API of the Notes server for one user, in memory, with small
 * pages. Snapshots are built from the log, as the server keeps them.
 */
class FakeServer {
  log: RemoteEntry[] = [];
  generation = "g1";
  account = "ann";
  signedIn = true;
  pageSize = 2;
  pushes = 0;
  /** What recovery requests sent: whether a registry came, and which notes. */
  recovered: { registry: boolean; notes: string[] }[] = [];

  readonly fetch = async (input: RequestInfo | URL, init: RequestInit = {}): Promise<Response> => {
    const url = new URL(String(input), "http://notes.test");
    const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
    if (!this.signedIn) return json(401, { error: "signedOut" });
    const generation = url.searchParams.get("generation");
    if (generation && generation !== this.generation) return json(409, { error: "generationMismatch", generation: this.generation });
    switch (url.pathname) {
      case "/api/session":
        return json(200, { account: this.account });
      case "/sync/push": {
        const body = JSON.parse(String(init.body)) as { account: string; ops: OutboxEntry[] };
        if (body.account !== this.account) return json(409, { error: "accountMismatch" });
        this.pushes++;
        for (const op of body.ops) this.store(op);
        return json(200, { generation: this.generation });
      }
      case "/sync/recover": {
        const body = JSON.parse(String(init.body)) as { account: string; generation: string; registry?: unknown; notes: { noteId: string }[] };
        if (body.generation !== this.generation) return json(409, { error: "generationMismatch", generation: this.generation });
        this.recovered.push({ registry: body.registry !== undefined && body.registry !== null, notes: body.notes.map((n) => n.noteId) });
        return json(200, { generation: this.generation });
      }
      case "/sync/pull": {
        const since = Number(url.searchParams.get("since"));
        const latest = this.log.length;
        if (since > latest) return json(409, { error: "generationMismatch", generation: this.generation });
        const ops = this.log.slice(since, since + this.pageSize);
        return json(200, { generation: this.generation, ops, latest, more: since + ops.length < latest });
      }
      case "/sync/bootstrap": {
        const after = url.searchParams.get("after") ?? "";
        const registry = new Registry("server");
        const docs = new Map<string, RgaDocument>();
        for (const e of this.log) {
          if (e.scope === "registry") registry.apply(e.payload);
          else {
            if (!docs.has(e.resourceId)) docs.set(e.resourceId, new RgaDocument("server"));
            docs.get(e.resourceId)!.applyRemote(e.payload);
          }
        }
        const ids = [...docs.keys()].sort().filter((id) => id > after);
        const page = ids.slice(0, 1);
        return json(200, {
          generation: this.generation,
          latest: this.log.length,
          registry: after === "" && this.log.length > 0 ? registry.exportState() : undefined,
          notes: page.map((id) => ({ noteId: id, state: docs.get(id)!.exportState(), modifiedAt: "2026-11-25T08:30:00Z" })),
          next: ids.length > 1 ? page[0] : "",
        });
      }
    }
    return json(404, {});
  };

  /** Stores an operation once, as the server's dedupe does. */
  store(op: OutboxEntry): void {
    if (this.log.some((e) => e.actor === op.actor && e.clock === op.clock && e.scope === op.scope && e.resourceId === op.resourceId)) return;
    this.log.push({ ...op, serverSeq: this.log.length + 1, receivedAt: "2026-11-25T08:30:00Z" });
  }

  /** Another device writes a note, in a session of its own. */
  writeNote(noteId: string, text: string): void {
    const actor = `other${this.log.length}`;
    const created = new Registry(actor).local({ type: "createNote", noteId, metadata });
    this.store({ scope: "registry", resourceId: "registry", actor: created.actorId, clock: created.lamport, wallTime: metadata.createdAt, payload: created });
    const insert = new RgaDocument(actor).insert(ROOT_ID, text);
    this.store({ scope: "note", resourceId: noteId, actor: insert.actorId, clock: insert.lamport, wallTime: metadata.createdAt, payload: insert });
  }
}

async function device(server: FakeServer) {
  const store = await NoteStore.open(`sync-engine-test-${databases++}`);
  const session = new Session(store, { saveDelayMs: 0 });
  const statuses: SyncStatus[] = [];
  const sync = new SyncEngine({
    store,
    clientId: session.actorId,
    fetch: server.fetch,
    locks: { request: (_name: string, work: () => Promise<void>) => work() } as unknown as LockManager,
    onRemote: () => undefined,
    onStatus: (s) => statuses.push(s),
  });
  const syncNow = async () => {
    sync.request();
    await sync.idle();
  };
  return { store, session, sync, statuses, syncNow };
}

test("a first sync pushes the device's notes, takes in the server's and pulls what came after", async () => {
  const server = new FakeServer();
  server.writeNote("01JDE2Q7K0000000000000000A", "First from elsewhere");
  server.writeNote("01JDE2Q7K0000000000000000B", "Second from elsewhere");
  const d = await device(server);
  await d.session.createNote(metadata, "Made here");
  await d.syncNow();

  assert.equal(await d.store.outboxCount(), 0);
  assert.deepEqual((await d.store.rows()).map((r) => r.text).sort(), ["First from elsewhere", "Made here", "Second from elsewhere"]);
  assert.deepEqual(await d.store.syncCursor(), { generation: "g1", serverSeq: 6 });
  assert.equal(await d.store.meta("account"), "ann");
  assert.deepEqual(d.sync.status(), { state: "synced", pending: 0 });
});

test("later syncs pull every page after the cursor", async () => {
  const server = new FakeServer();
  const d = await device(server);
  await d.syncNow();
  for (const id of ["A", "B", "C"]) server.writeNote(`01JDE2Q7K000000000000000${id}0`, `Note ${id}`);
  await d.syncNow();
  assert.equal((await d.store.rows()).length, 3);
  assert.deepEqual(await d.store.syncCursor(), { generation: "g1", serverSeq: 6 });
});

test("a device bound to another account pushes and pulls nothing", async () => {
  const server = new FakeServer();
  const d = await device(server);
  await d.store.setMeta("account", "bob");
  await d.session.createNote(metadata, "Bob's note");
  server.writeNote("01JDE2Q7K0000000000000000A", "Ann's note");
  await d.syncNow();
  assert.deepEqual(d.sync.status(), { state: "otherAccount", pending: 2, accounts: { signedIn: "ann", bound: "bob" } });
  assert.equal(server.pushes, 0);
  assert.deepEqual((await d.store.rows()).map((r) => r.text), ["Bob's note"]);
});

test("signed out, changes stay on the device and are counted", async () => {
  const server = new FakeServer();
  server.signedIn = false;
  const d = await device(server);
  await d.session.createNote(metadata, "Offline thought");
  await d.syncNow();
  assert.deepEqual(d.sync.status(), { state: "signedOut", pending: 2 });

  server.signedIn = true;
  await d.syncNow();
  assert.deepEqual(d.sync.status(), { state: "synced", pending: 0 });
  assert.equal(server.log.length, 2);
});

test("after the server was restored, the device sends its states back before it pulls again", async () => {
  const server = new FakeServer();
  server.writeNote("01JDE2Q7K0000000000000000A", "Before the restore");
  const d = await device(server);
  await d.syncNow();
  // A restore loses everything; the device's state is the only copy left.
  server.generation = "g2";
  server.log = [];
  await d.syncNow();
  assert.deepEqual(server.recovered, [
    { registry: true, notes: [] },
    { registry: false, notes: ["01JDE2Q7K0000000000000000A"] },
  ]);
  assert.deepEqual(d.sync.status(), { state: "synced", pending: 0 });
  assert.deepEqual(await d.store.syncCursor(), { generation: "g2", serverSeq: 0 });
  assert.deepEqual((await d.store.rows()).map((r) => r.text), ["Before the restore"]);
});

test("after the session changes to another account, the device pulls nothing of it", async () => {
  const server = new FakeServer();
  const d = await device(server);
  await d.syncNow();
  server.account = "bob";
  server.writeNote("01JDE2Q7K0000000000000000A", "Bob's note");
  await d.syncNow();
  assert.deepEqual(d.sync.status(), { state: "otherAccount", pending: 0, accounts: { signedIn: "bob", bound: "ann" } });
  assert.equal((await d.store.rows()).length, 0);
});
