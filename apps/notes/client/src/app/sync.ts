/**
 * Syncs this device's database with the server (notes-spec §5): uploads
 * attachments and then pushes the outbox, takes in a snapshot on a device's
 * first sync, and pulls what other devices pushed. Every tab runs an
 * engine; a Web Lock lets one sync at a time, so tabs never pull the same
 * page twice or move the cursor past each other. After a sync it fetches
 * the attachments its notes refer to and it does not have (notes-spec §11).
 */

import type { RegistryState } from "../crdt/registry.js";
import { attachmentHashes } from "../domain/attachments.js";
import { entryNoteId, type AttachmentRecord, type NoteRow, type NoteStore, type RemoteEntry, type RestoreRequired, type SnapshotNote, type SyncCursor } from "../storage/note-store.js";

/**
 * Where sync stands:
 * - synced: the last sync reached the server;
 * - offline: the browser has no network;
 * - unreachable: the server did not answer, or answered with an error;
 * - signedOut: the server needs a sign-in;
 * - otherAccount: this database belongs to another account than the one
 *   signed in, so nothing is synced (notes-spec §5.6);
 * - restored: the server was restored from a backup again while this
 *   device recovered from an earlier restore; the next sync starts over.
 */
export type SyncState = "synced" | "offline" | "unreachable" | "signedOut" | "otherAccount" | "restored";

export type SyncStatus = {
  state: SyncState;
  /** Changes saved on this device that the server does not have yet. */
  pending: number;
  /** For otherAccount: who is signed in, and whose notes this database holds. */
  accounts?: { signedIn: string; bound: string };
};

export type SyncOptions = {
  store: NoteStore;
  /** The id the server records this session's pull cursor under. */
  clientId: string;
  /** Called with the rows a pull or snapshot changed, once saved. */
  onRemote: (rows: NoteRow[]) => void;
  /**
   * Called after a sync whose push the server answered with purged notes
   * to restore (notes-spec §4.5); it saves their restores, which the next
   * sync pushes, and resolves to whether it saved any.
   */
  restorePurged: (asked: RestoreRequired[]) => Promise<boolean>;
  /** Called once an attachment fetched from the server is saved. */
  onAttachment?: (hash: string) => void;
  onStatus: (status: SyncStatus) => void;
  fetch?: typeof fetch;
  locks?: LockManager;
  /** How often to sync while the app is visible. */
  intervalMs?: number;
};

/** The bound account of a database, in `meta` (notes-spec §5.6). */
const ACCOUNT = "account";
const LAST_SYNCED = "lastSynced";
const LOCK = "a4-notes-sync";
const INTERVAL_MS = 30_000;
const REQUEST_TIMEOUT_MS = 20_000;
/** At most this many outbox entries per push; the server takes 5000. */
const PUSH_BATCH = 500;
/** At most this many notes, and about this many bytes, per recovery request. */
const RECOVER_NOTES = 200;
const RECOVER_BYTES = 4 << 20;
/** At most this many hashes per missing check; the server takes 1000. */
const MISSING_BATCH = 500;
/** Attachments fetched at the same time. */
const FETCHES = 3;
/** How long an attachment the server did not have waits before it is asked for again. */
const FETCH_RETRY_MS = 5 * 60_000;
/** Attachments upload with more time than other requests: they are up to 16 MiB. */
const UPLOAD_TIMEOUT_MS = 120_000;

/** A sync step stopped: sync stands at `state` until the next try. */
class Stopped extends Error {
  constructor(
    readonly state: SyncState,
    readonly accounts?: SyncStatus["accounts"],
    /** For restored: the server's generation now. */
    readonly generation?: string,
  ) {
    super(state);
  }
}

type ErrorBody = { error?: string; generation?: string };
type PushBody = { generation: string; restoreRequired?: RestoreRequired[] };
type PullBody = { generation: string; ops: RemoteEntry[]; latest: number; more: boolean };
type SnapshotBody = {
  generation: string;
  latest: number;
  registry?: RegistryState;
  notes: { noteId: string; state: SnapshotNote["state"]; modifiedAt: string }[];
  next: string;
};

export class SyncEngine {
  private readonly store: NoteStore;
  private readonly fetch: typeof fetch;
  private readonly locks: LockManager;
  private running: Promise<void> | null = null;
  private again = false;
  private timer: ReturnType<typeof setInterval> | undefined;
  private account: string | null = null;
  private statusValue: SyncStatus = { state: "synced", pending: 0 };
  /** Notes whose attachments to look for after the next sync; null for every note. */
  private toScan: Set<string> | null = null;
  /** Attachments being fetched, so each is fetched once at a time. */
  private readonly fetching = new Map<string, Promise<boolean>>();
  /** When an attachment the server did not have was last asked for. */
  private readonly notOnServer = new Map<string, number>();

  constructor(private readonly options: SyncOptions) {
    this.store = options.store;
    this.fetch = options.fetch ?? globalThis.fetch.bind(globalThis);
    this.locks = options.locks ?? navigator.locks;
  }

  status(): SyncStatus {
    return this.statusValue;
  }

  /** Syncs now, on `online` and on returning to the app, and on an interval while visible. */
  start(): void {
    addEventListener("online", this.onOnline);
    addEventListener("offline", this.onOffline);
    document.addEventListener("visibilitychange", this.onVisibility);
    this.timer = setInterval(() => {
      if (document.visibilityState === "visible") this.request();
    }, this.options.intervalMs ?? INTERVAL_MS);
    this.request();
  }

  stop(): void {
    removeEventListener("online", this.onOnline);
    removeEventListener("offline", this.onOffline);
    document.removeEventListener("visibilitychange", this.onVisibility);
    clearInterval(this.timer);
  }

  /** The account signed in, as the last sync found it; null when signed out or not known yet. */
  signedInAccount(): string | null {
    return this.account;
  }

  /** Whose notes the database holds; undefined until its first sync. */
  boundAccount(): Promise<string | undefined> {
    return this.store.meta<string>(ACCOUNT);
  }

  /** When this database last synced, by any tab: an ISO time, or undefined. */
  lastSynced(): Promise<string | undefined> {
    return this.store.meta<string>(LAST_SYNCED);
  }

  /** Called after a local save: pushes it, or counts it while sync is stopped. */
  localSaved(): void {
    if (this.statusValue.state === "synced") this.request();
    else void this.store.outboxCount().then((pending) => this.setStatus({ ...this.statusValue, pending }));
  }

  /**
   * Asks for a sync. Requests while one runs make one more sync after it,
   * so saves made during a push are pushed too.
   */
  request(): void {
    if (this.running) {
      this.again = true;
      return;
    }
    this.running = this.run().finally(() => {
      this.running = null;
      if (this.again) {
        this.again = false;
        this.request();
      }
    });
  }

  /** Resolves once no sync runs or waits to run. */
  async idle(): Promise<void> {
    while (this.running) await this.running;
  }

  private readonly onOnline = () => this.request();
  private readonly onOffline = () => void this.stopAt("offline");
  private readonly onVisibility = () => {
    if (document.visibilityState === "visible") this.request();
  };

  private async run(): Promise<void> {
    if (navigator.onLine === false) return this.stopAt("offline");
    try {
      await this.locks.request(LOCK, () => this.sync());
      await this.store.setMeta(LAST_SYNCED, new Date().toISOString());
      this.setStatus({ state: "synced", pending: await this.store.outboxCount() });
    } catch (err) {
      if (!(err instanceof Stopped)) console.error("sync failed", err);
      await this.stopAt(err instanceof Stopped ? err.state : "unreachable", err instanceof Stopped ? err.accounts : undefined);
      return;
    }
    // The notes are synced; their attachments follow, without holding sync up.
    await this.fetchReferenced().catch((err: unknown) => console.error("fetching attachments failed", err));
  }

  /**
   * Fetches the attachments the notes refer to and this device does not
   * have: of every note after the first sync of this session, then of the
   * notes later syncs changed.
   */
  private async fetchReferenced(): Promise<void> {
    const scan = this.toScan;
    this.toScan = new Set();
    const rows = scan === null ? await this.store.rows() : (await Promise.all([...scan].map((id) => this.store.row(id)))).filter((r) => r !== undefined);
    const wanted = [...new Set(rows.flatMap((r) => attachmentHashes(r.text)))];
    const have = await this.store.hasAttachments(wanted);
    const now = Date.now();
    const missing = wanted.filter((h) => !have.has(h) && now - (this.notOnServer.get(h) ?? -Infinity) >= FETCH_RETRY_MS);
    const workers = Array.from({ length: Math.min(FETCHES, missing.length) }, async () => {
      for (let h = missing.pop(); h !== undefined; h = missing.pop()) {
        if (await this.fetchAttachment(h)) continue;
        // Out of reach: look at every note again after the next sync.
        this.toScan = null;
        return;
      }
    });
    await Promise.all(workers);
  }

  /**
   * Fetches an attachment from the server and keeps it on this device.
   * Resolves to whether the server could be asked: false when it is out of
   * reach, true when it answered, with the attachment or without it.
   */
  fetchAttachment(hash: string): Promise<boolean> {
    let fetching = this.fetching.get(hash);
    if (!fetching) {
      fetching = this.download(hash).finally(() => this.fetching.delete(hash));
      this.fetching.set(hash, fetching);
    }
    return fetching;
  }

  private async download(hash: string): Promise<boolean> {
    let response: Response;
    try {
      response = await this.fetch(`/attachments/${hash}`, { credentials: "same-origin", signal: AbortSignal.timeout(UPLOAD_TIMEOUT_MS) });
    } catch {
      return false;
    }
    if (response.status === 404) {
      // No device has uploaded it yet; ask again later.
      this.notOnServer.set(hash, Date.now());
      return true;
    }
    if (!response.ok) return false;
    const type = response.headers.get("Content-Type") ?? "application/octet-stream";
    await this.store.keepFetchedAttachment({ hash, type, bytes: await response.arrayBuffer() });
    this.notOnServer.delete(hash);
    this.options.onAttachment?.(hash);
    return true;
  }

  private async stopAt(state: SyncState, accounts?: SyncStatus["accounts"]): Promise<void> {
    const pending = await this.store.outboxCount();
    this.setStatus(accounts ? { state, pending, accounts } : { state, pending });
  }

  private async sync(): Promise<void> {
    const account = await this.bindAccount();
    const asked = await this.push(account);
    const cursor = await this.store.syncCursor();
    if (cursor === undefined) {
      await this.pull(await this.bootstrap());
    } else {
      try {
        await this.pull(cursor);
      } catch (err) {
        if (!(err instanceof Stopped && err.state === "restored" && err.generation)) throw err;
        await this.recover(account, err.generation);
        await this.pull(await this.bootstrap());
      }
    }
    // Restored once the pull has brought the purge: a restore comes after
    // it. The sync after this one pushes the restores.
    if (asked.length > 0 && (await this.options.restorePurged(asked))) this.again = true;
  }

  /**
   * After a restore from backup (notes-spec §5.8), sends this device's
   * registry and note states, in batches, so the server gets back what it
   * lost. Only then does the device forget its cursor, to take in the
   * server's snapshot like a new device, merging it into what it has. An
   * interrupted recovery starts again at the next sync: the server stores
   * nothing twice.
   */
  private async recover(account: string, generation: string): Promise<void> {
    // Note states are sent as the JSON they are, joined into batches.
    const post = (fields: string) =>
      this.call("/sync/recover", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: `{"account":${JSON.stringify(account)},"generation":${JSON.stringify(generation)},${fields}}`,
      });
    await post(`"registry":${JSON.stringify((await this.store.registryState()) ?? null)},"notes":[]`);
    let batch: string[] = [];
    let bytes = 0;
    const flush = async () => {
      if (batch.length > 0) await post(`"notes":[${batch.join(",")}]`);
      batch = [];
      bytes = 0;
    };
    for (let after = ""; ; ) {
      const page = await this.store.noteStates(after, RECOVER_NOTES);
      for (const note of page) {
        const json = JSON.stringify(note);
        if (batch.length === RECOVER_NOTES || (batch.length > 0 && bytes + json.length > RECOVER_BYTES)) await flush();
        batch.push(json);
        bytes += json.length;
      }
      if (page.length < RECOVER_NOTES) break;
      after = page[page.length - 1].noteId;
    }
    await flush();
    await this.uploadMissing();
    await this.store.forgetSyncCursor();
  }

  /** Uploads the attachments this device has that the server lost (notes-spec §11). */
  private async uploadMissing(): Promise<void> {
    const hashes = await this.store.attachmentHashes();
    for (let i = 0; i < hashes.length; i += MISSING_BATCH) {
      const { missing } = await this.call<{ missing: string[] }>("/attachments/missing", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ hashes: hashes.slice(i, i + MISSING_BATCH) }),
      });
      for (const hash of missing) {
        const a = await this.store.attachment(hash);
        if (a) await this.upload(a);
      }
    }
  }

  private async upload(a: AttachmentRecord): Promise<void> {
    await this.call(`/attachments/${a.hash}`, { method: "PUT", headers: { "Content-Type": a.type }, body: a.bytes }, UPLOAD_TIMEOUT_MS);
    await this.store.markUploaded(a.hash);
  }

  /**
   * The account signed in, once this database is bound to it. The first
   * sync binds the database; notes made before it join the account. Asked
   * at every sync: the session may have changed to another account since
   * the last one, and pulls would then bring that account's notes.
   */
  private async bindAccount(): Promise<string> {
    const { account } = await this.call<{ account: string }>("/api/session");
    this.account = account;
    const bound = await this.store.meta<string>(ACCOUNT);
    if (bound === undefined) {
      await this.store.setMeta(ACCOUNT, this.account);
    } else if (bound !== this.account) {
      throw new Stopped("otherAccount", { signedIn: this.account, bound });
    }
    return this.account;
  }

  /**
   * Uploads the attachments the server has not acknowledged, then pushes the
   * outbox in batches, so no operation reaches the server before the
   * attachments it refers to (notes-spec §11). The server keeps what it has
   * already.
   */
  private async push(account: string): Promise<RestoreRequired[]> {
    for (;;) {
      const pending = await this.store.pendingAttachments(10);
      if (pending.length === 0) break;
      // The server may have it already, from another device.
      const { missing } = await this.call<{ missing: string[] }>("/attachments/missing", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ hashes: pending.map((a) => a.hash) }),
      });
      for (const a of pending) {
        if (missing.includes(a.hash)) await this.upload(a);
        else await this.store.markUploaded(a.hash);
      }
      if (pending.length < 10) break;
    }
    // Operations for a purged note stay until its restore is pushed; a
    // restore the server refused is dropped (notes-spec §4.5).
    const asked = new Map<string, RestoreRequired>();
    for (let after: IDBValidKey | undefined; ; ) {
      const { keys, entries } = await this.store.outboxPage(PUSH_BATCH, after);
      if (entries.length === 0) break;
      const body = await this.call<PushBody>("/sync/push", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ account, ops: entries }) });
      for (const r of body.restoreRequired ?? []) asked.set(r.noteId, r);
      const kept = (i: number) => asked.has(entryNoteId(entries[i])) && !(entries[i].scope === "registry" && entries[i].payload.type === "restoreNote");
      await this.store.removeFromOutbox(keys.filter((_, i) => !kept(i)));
      if (entries.length < PUSH_BATCH) break;
      after = keys[keys.length - 1];
    }
    await this.store.sweepPurged();
    return [...asked.values()];
  }

  /**
   * Takes in the server's states on a device's first sync, merging them
   * into what the device has, and returns where to pull from.
   */
  private async bootstrap(): Promise<SyncCursor> {
    const first = await this.call<SnapshotBody>("/sync/bootstrap");
    const cursor = { generation: first.generation, serverSeq: first.latest };
    for (let page = first; ; ) {
      const rows = await this.store.applySnapshot({ registry: page.registry, notes: page.notes });
      this.remoteRows(rows);
      if (page.next === "") break;
      page = await this.call<SnapshotBody>(`/sync/bootstrap?after=${encodeURIComponent(page.next)}&generation=${encodeURIComponent(cursor.generation)}`);
    }
    await this.store.setSyncCursor(cursor);
    return cursor;
  }

  /**
   * Pulls every page after the cursor. Each page is saved together with the
   * cursor after it, so the cursor never runs ahead of what is saved
   * (notes-spec §5.1).
   */
  private async pull(cursor: SyncCursor): Promise<void> {
    for (let since = cursor.serverSeq; ; ) {
      const page = await this.call<PullBody>(
        `/sync/pull?since=${since}&clientId=${encodeURIComponent(this.options.clientId)}&generation=${encodeURIComponent(cursor.generation)}`,
      );
      if (page.ops.length === 0) return;
      since = page.ops[page.ops.length - 1].serverSeq;
      const rows = await this.store.applyRemote(page.ops, { generation: cursor.generation, serverSeq: since });
      this.remoteRows(rows);
      if (!page.more) return;
    }
  }

  /** Rows a sync changed: shown, and their attachments looked for after it. */
  private remoteRows(rows: NoteRow[]): void {
    for (const r of rows) this.toScan?.add(r.noteId);
    this.options.onRemote(rows);
  }

  /**
   * Calls the server and returns its JSON answer, or undefined for an answer
   * without a body; throws Stopped when it refuses.
   */
  private async call<T = unknown>(path: string, init: RequestInit = {}, timeoutMs = REQUEST_TIMEOUT_MS): Promise<T> {
    let response: Response;
    try {
      response = await this.fetch(path, { ...init, credentials: "same-origin", signal: AbortSignal.timeout(timeoutMs) });
    } catch {
      throw new Stopped(navigator.onLine === false ? "offline" : "unreachable");
    }
    if (response.status === 204) return undefined as T;
    if (response.ok) return (await response.json()) as T;
    const body = (await response.json().catch(() => ({}))) as ErrorBody;
    if (response.status === 401) {
      this.account = null;
      throw new Stopped("signedOut");
    }
    if (body.error === "accountMismatch") {
      // Signed in as someone else since this sync began: ask who.
      this.again = true;
      throw new Stopped("otherAccount");
    }
    if (body.error === "generationMismatch") throw new Stopped("restored", undefined, body.generation);
    console.error(`sync: ${path} answered ${response.status}`, body);
    throw new Stopped("unreachable");
  }

  private setStatus(status: SyncStatus): void {
    const same = (a: SyncStatus["accounts"], b: SyncStatus["accounts"]) => a?.signedIn === b?.signedIn && a?.bound === b?.bound;
    if (status.state === this.statusValue.state && status.pending === this.statusValue.pending && same(status.accounts, this.statusValue.accounts)) return;
    this.statusValue = status;
    this.options.onStatus(status);
  }
}
