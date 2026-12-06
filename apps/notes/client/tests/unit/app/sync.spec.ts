import "fake-indexeddb/auto";
import test from "node:test";
import assert from "node:assert/strict";
import { entryNoteId, NoteStore, type OutboxEntry, type RemoteEntry, type RestoreRequired } from "../../../src/storage/note-store.js";
import { Session } from "../../../src/app/session.js";
import { SyncEngine, type SyncStatus } from "../../../src/app/sync.js";
import { RgaDocument, ROOT_ID } from "../../../src/crdt/rga.js";
import { Registry, type Metadata } from "../../../src/crdt/registry.js";
import { attachmentReference, sha256Hex } from "../../../src/domain/attachments.js";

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
  /** The latest server sequence; a purge removes entries from the log. */
  seq = 0;
  /** Purged notes, with the server sequence of their purge (notes-spec §4.5). */
  tombstones = new Map<string, number>();
  generation = "g1";
  account = "ann";
  signedIn = true;
  pageSize = 2;
  pushes = 0;
  /** What recovery requests sent: whether a registry came, and which notes. */
  recovered: { registry: boolean; notes: string[] }[] = [];
  attachments = new Map<string, { type: string; bytes: ArrayBuffer }>();
  /** Every request, as "METHOD /path", in order. */
  requests: string[] = [];
  /** Whether uploading attachments works. */
  uploads = true;

  readonly fetch = async (input: RequestInfo | URL, init: RequestInit = {}): Promise<Response> => {
    const url = new URL(String(input), "http://notes.test");
    const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
    this.requests.push(`${init.method ?? "GET"} ${url.pathname}`);
    if (!this.signedIn) return json(401, { error: "signedOut" });
    const attachment = /^\/attachments\/([0-9a-f]{64})$/.exec(url.pathname)?.[1];
    if (attachment && init.method === "PUT") {
      if (!this.uploads) throw new TypeError("network error");
      const bytes = init.body as ArrayBuffer;
      if ((await sha256Hex(bytes)) !== attachment) return json(400, { error: "invalid" });
      this.attachments.set(attachment, { type: new Headers(init.headers).get("Content-Type") ?? "", bytes });
      return new Response(null, { status: 204 });
    }
    if (attachment) {
      const a = this.attachments.get(attachment);
      return a ? new Response(a.bytes, { status: 200, headers: { "Content-Type": a.type } }) : json(404, { error: "invalid" });
    }
    const generation = url.searchParams.get("generation");
    if (generation && generation !== this.generation) return json(409, { error: "generationMismatch", generation: this.generation });
    switch (url.pathname) {
      case "/api/session":
        return json(200, { account: this.account });
      case "/attachments/missing": {
        const { hashes } = JSON.parse(String(init.body)) as { hashes: string[] };
        return json(200, { missing: hashes.filter((h) => !this.attachments.has(h)) });
      }
      case "/sync/push": {
        const body = JSON.parse(String(init.body)) as { account: string; ops: OutboxEntry[] };
        if (body.account !== this.account) return json(409, { error: "accountMismatch" });
        this.pushes++;
        const restoreRequired = new Map<string, RestoreRequired>();
        for (const op of body.ops) {
          const asked = this.store(op);
          if (asked) restoreRequired.set(asked.noteId, asked);
        }
        return json(200, { generation: this.generation, restoreRequired: [...restoreRequired.values()] });
      }
      case "/sync/recover": {
        const body = JSON.parse(String(init.body)) as { account: string; generation: string; registry?: unknown; notes: { noteId: string }[] };
        if (body.generation !== this.generation) return json(409, { error: "generationMismatch", generation: this.generation });
        this.recovered.push({ registry: body.registry !== undefined && body.registry !== null, notes: body.notes.map((n) => n.noteId) });
        return json(200, { generation: this.generation });
      }
      case "/sync/pull": {
        const since = Number(url.searchParams.get("since"));
        const latest = this.seq;
        if (since > latest) return json(409, { error: "generationMismatch", generation: this.generation });
        const after = this.log.filter((e) => e.serverSeq > since);
        const ops = after.slice(0, this.pageSize);
        return json(200, { generation: this.generation, ops, latest, more: after.length > ops.length });
      }
      case "/sync/bootstrap": {
        const after = url.searchParams.get("after") ?? "";
        const registry = new Registry("server");
        const docs = new Map<string, RgaDocument>();
        for (const e of this.log) {
          if (e.scope === "registry") {
            registry.apply(e.payload);
            if (e.payload.type === "purgeNote") docs.delete(e.payload.noteId);
            if (e.payload.type === "restoreNote") docs.set(e.payload.noteId, RgaDocument.loadState("server", e.payload.state));
          } else {
            if (!docs.has(e.resourceId)) docs.set(e.resourceId, new RgaDocument("server"));
            docs.get(e.resourceId)!.applyRemote(e.payload);
          }
        }
        const ids = [...docs.keys()].sort().filter((id) => id > after);
        const page = ids.slice(0, 1);
        return json(200, {
          generation: this.generation,
          latest: this.seq,
          registry: after === "" && this.log.length > 0 ? registry.exportState() : undefined,
          notes: page.map((id) => ({ noteId: id, state: docs.get(id)!.exportState(), modifiedAt: "2026-11-25T08:30:00Z" })),
          next: ids.length > 1 ? page[0] : "",
        });
      }
    }
    return json(404, {});
  };

  /**
   * Stores an operation once, as the server's dedupe does. Nothing is
   * stored for a purged note: its edits ask for a restore, which is taken
   * only while it answers the note's purge.
   */
  store(op: OutboxEntry): RestoreRequired | undefined {
    if (this.log.some((e) => e.actor === op.actor && e.clock === op.clock && e.scope === op.scope && e.resourceId === op.resourceId)) return;
    const noteId = entryNoteId(op);
    const type = op.scope === "registry" ? op.payload.type : "text";
    const purgedAt = this.tombstones.get(noteId);
    if (purgedAt !== undefined) {
      if (op.scope === "registry" && op.payload.type === "restoreNote" && op.payload.purgedAtServerSeq === purgedAt) {
        this.tombstones.delete(noteId);
        this.append(op);
        return;
      }
      return type === "purgeNote" || type === "restoreNote" ? undefined : { noteId, purgedAtServerSeq: purgedAt };
    }
    if (type === "restoreNote") return;
    const stored = this.append(op);
    if (type === "purgeNote") {
      this.log = this.log.filter((e) => e === stored || entryNoteId(e) !== noteId);
      this.tombstones.set(noteId, stored.serverSeq);
    }
  }

  private append(op: OutboxEntry): RemoteEntry {
    const stored = { ...op, serverSeq: ++this.seq, receivedAt: "2026-11-25T08:30:00Z" };
    this.log.push(stored);
    return stored;
  }

  /** The registry as the log makes it. */
  registry(): Registry {
    const registry = new Registry("server");
    for (const e of this.log) if (e.scope === "registry") registry.apply(e.payload);
    return registry;
  }

  /** The text of a note as the log makes it, or undefined for none. */
  text(noteId: string): string | undefined {
    let doc: RgaDocument | undefined;
    for (const e of this.log) {
      if (e.scope === "registry" && e.payload.noteId === noteId && e.payload.type === "restoreNote") doc = RgaDocument.loadState("server", e.payload.state);
      if (e.scope === "note" && e.resourceId === noteId) (doc ??= new RgaDocument("server")).applyRemote(e.payload);
    }
    return doc?.visibleText();
  }

  /** Another device purges a note. */
  purge(noteId: string): number {
    const registry = this.registry();
    const purge = Registry.loadState(`other${this.seq}`, registry.exportState()).local({ type: "purgeNote", noteId });
    this.store({ scope: "registry", resourceId: "registry", actor: purge.actorId, clock: purge.lamport, wallTime: metadata.createdAt, payload: purge });
    return this.tombstones.get(noteId)!;
  }

  /** Another device uploads an attachment. */
  async upload(bytes: ArrayBuffer, type: string): Promise<string> {
    const hash = await sha256Hex(bytes);
    this.attachments.set(hash, { type, bytes });
    return hash;
  }

  /** Another device writes a note, in a session of its own. */
  writeNote(noteId: string, text: string): void {
    const actor = `other${this.seq}`;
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
    restorePurged: async (asked) => {
      if (!restoring) return false;
      const saved = await session.restorePurged(asked);
      const then = afterRestore;
      afterRestore = undefined;
      await then?.();
      return saved;
    },
  });
  // Off, the tab closes between hearing of a purge and restoring.
  let restoring = true;
  // Runs once, after the next restores are saved and before they are pushed.
  let afterRestore: (() => Promise<unknown>) | undefined;
  const syncNow = async () => {
    sync.request();
    await sync.idle();
  };
  return {
    store,
    session,
    sync,
    statuses,
    syncNow,
    restoring: (on: boolean) => {
      restoring = on;
    },
    afterRestore: (then: () => Promise<unknown>) => {
      afterRestore = then;
    },
  };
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
  server.seq = 0;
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

const photo = new TextEncoder().encode("\x89PNG a photo of the garden").buffer as ArrayBuffer;

/** Saves a new note on a device that embeds a new attachment, as pasting an image does. */
async function noteWithPhoto(store: NoteStore, noteId: string): Promise<string> {
  const hash = await sha256Hex(photo);
  const actor = `paste${databases}`;
  const registry = { type: "createNote" as const, noteId, metadata };
  const insert = new RgaDocument(actor).insert(ROOT_ID, `Garden\n${attachmentReference(hash, "image/png", "garden.png")}`);
  await store.saveLocal({ actorId: actor, notes: [{ noteId, ops: [insert] }], registry: [registry], attachments: [{ hash, type: "image/png", bytes: photo }], wallTime: metadata.createdAt });
  return hash;
}

test("an attachment is uploaded before the operations that embed it, and they wait while it cannot be", async () => {
  const server = new FakeServer();
  const d = await device(server);
  server.uploads = false;
  const hash = await noteWithPhoto(d.store, "01JDE2Q7K0000000000000000A");
  await d.syncNow();
  assert.equal(server.pushes, 0, "the note was pushed before its attachment");
  assert.equal(d.sync.status().state, "unreachable");

  server.uploads = true;
  await d.syncNow();
  const put = server.requests.indexOf(`PUT /attachments/${hash}`);
  assert.ok(put >= 0 && put < server.requests.lastIndexOf("POST /sync/push"), server.requests.join(", "));
  assert.deepEqual(new Uint8Array(server.attachments.get(hash)!.bytes), new Uint8Array(photo));
  assert.equal(server.attachments.get(hash)!.type, "image/png");
  assert.deepEqual(await d.store.pendingAttachments(10), []);

  // Uploaded: later syncs leave it alone.
  const before = server.requests.length;
  await d.syncNow();
  assert.ok(!server.requests.slice(before).includes(`PUT /attachments/${hash}`));
});

test("a device fetches the attachments of the notes it pulls", async () => {
  const server = new FakeServer();
  const a = await device(server);
  const hash = await noteWithPhoto(a.store, "01JDE2Q7K0000000000000000A");
  await a.syncNow();

  const b = await device(server);
  await b.syncNow();
  const kept = await b.store.attachment(hash);
  assert.deepEqual(new Uint8Array(kept!.bytes), new Uint8Array(photo));
  assert.equal(kept!.type, "image/png");
  assert.equal(kept!.uploaded, 1, "a fetched attachment is not uploaded again");
});

test("a note arrives before its attachment, which is fetched once a device has uploaded it", async () => {
  const server = new FakeServer();
  const hash = await sha256Hex(photo);
  server.writeNote("01JDE2Q7K0000000000000000A", `Garden\n${attachmentReference(hash, "image/png", "garden.png")}`);
  const d = await device(server);
  await d.syncNow();
  assert.equal((await d.store.rows())[0].text.startsWith("Garden"), true);
  assert.deepEqual(d.sync.status(), { state: "synced", pending: 0 }, "a missing attachment does not hold sync up");
  assert.equal(await d.store.attachment(hash), undefined);

  // Showing the note asks for it again.
  await server.upload(photo, "image/png");
  assert.equal(await d.sync.fetchAttachment(hash), true);
  assert.ok(await d.store.attachment(hash));
});

test("after the server was restored, the device uploads the attachments it lost", async () => {
  const server = new FakeServer();
  const d = await device(server);
  const hash = await noteWithPhoto(d.store, "01JDE2Q7K0000000000000000A");
  await d.syncNow();
  server.generation = "g2";
  server.log = [];
  server.attachments.clear();
  await d.syncNow();
  assert.deepEqual(d.sync.status(), { state: "synced", pending: 0 });
  assert.ok(server.attachments.has(hash));
});

const NOTE = "01JDE2Q7K0000000000000000A";

/** Appends text to a saved note, as typing at its end does. */
async function append(d: Awaited<ReturnType<typeof device>>, noteId: string, text: string): Promise<void> {
  await d.session.editNote(noteId, (current) => ({ edits: [{ from: [...current].length, to: [...current].length, insert: text }], attachments: [] }));
}

test("a note purged on another device leaves this one, then its text and the attachments only it had", async () => {
  const server = new FakeServer();
  const d = await device(server);
  const hash = await noteWithPhoto(d.store, NOTE);
  await d.syncNow();
  server.purge(NOTE);

  await d.syncNow();
  const row = await d.store.row(NOTE);
  assert.equal(row?.purged, true);
  assert.equal(row?.metadata, null);
  assert.equal(row?.text, "");
  // Its text and attachment go at the next sync, once nothing waits to be pushed for it.
  await d.syncNow();
  assert.equal(await d.store.crdtState(NOTE), undefined);
  assert.equal(await d.store.attachment(hash), undefined);
});

test("edits to a note purged elsewhere bring it back into Trash, with the edits, on every device", async () => {
  const server = new FakeServer();
  const a = await device(server);
  const { noteId } = await a.session.createNote(metadata, "Draft");
  await a.syncNow();
  server.purge(noteId);

  // Edited where the purge has not arrived yet: the push asks for a
  // restore, which the sync after it pushes, before the edit.
  await append(a, noteId, " and more");
  await a.syncNow();
  assert.equal(server.text(noteId), "Draft and more");
  assert.equal(server.registry().note(noteId)?.trashed.value, true);
  assert.equal(await a.store.outboxCount(), 0);
  const row = await a.store.row(noteId);
  assert.equal(row?.trashed, true);
  assert.equal(row?.text, "Draft and more");
  assert.equal(row?.purged, undefined);

  const b = await device(server);
  await b.syncNow();
  assert.equal((await b.store.row(noteId))?.text, "Draft and more");
  assert.equal((await b.store.row(noteId))?.trashed, true);
});

test("a tab that closes between hearing of the purge and restoring restores at its next sync", async () => {
  const server = new FakeServer();
  const a = await device(server);
  const { noteId } = await a.session.createNote(metadata, "Draft");
  await a.syncNow();
  server.purge(noteId);
  await append(a, noteId, "!");
  a.restoring(false);
  await a.syncNow();
  assert.equal(await a.store.outboxCount(), 1, "the edit waits for the restore");
  assert.equal((await a.store.row(noteId))?.purged, true);

  a.restoring(true);
  await a.syncNow();
  await a.syncNow();
  assert.equal(server.text(noteId), "Draft!");
  assert.equal(server.tombstones.size, 0);
});

test("a restore another device made first is refused, and the edits are stored as they are", async () => {
  const server = new FakeServer();
  const a = await device(server);
  const { noteId } = await a.session.createNote(metadata, "Draft");
  await a.syncNow();
  const c = await device(server);
  await c.syncNow();
  server.purge(noteId);
  await append(a, noteId, " A");
  await append(c, noteId, " C");
  // C restores the note while A's restore waits to be pushed.
  a.afterRestore(() => c.syncNow());
  await a.syncNow();

  assert.equal(server.log.filter((e) => e.scope === "registry" && e.payload.type === "restoreNote").length, 1);
  assert.ok(["Draft A C", "Draft C A"].includes(server.text(noteId)!), String(server.text(noteId)));
  assert.equal(await a.store.outboxCount(), 0);
});

test("a restore refused because the note was purged again is made again for the new purge", async () => {
  const server = new FakeServer();
  const a = await device(server);
  const { noteId } = await a.session.createNote(metadata, "Draft");
  await a.syncNow();
  const c = await device(server);
  await c.syncNow();
  const first = server.purge(noteId);
  await append(a, noteId, " A");
  await append(c, noteId, " C");
  // While A's restore waits to be pushed, C restores and the note is purged again.
  a.afterRestore(async () => {
    await c.syncNow();
    server.purge(noteId);
  });
  await a.syncNow();

  assert.equal(server.tombstones.size, 0);
  const restores = server.log.filter((e) => e.scope === "registry" && e.payload.type === "restoreNote");
  assert.equal(restores.length, 1);
  assert.notEqual(restores[0].payload.type === "restoreNote" && restores[0].payload.purgedAtServerSeq, first, "the restore of the first purge was taken");
  // The second purge removed C's edits, as the person purging saw them; A's come back.
  assert.equal(server.text(noteId), "Draft A");
  assert.equal(server.registry().note(noteId)?.trashed.value, true);
  assert.equal(await a.store.outboxCount(), 0);
});
