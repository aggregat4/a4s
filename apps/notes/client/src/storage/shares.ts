/**
 * Content shared into Notes from other apps (notes-spec §8), kept until
 * the app makes notes of it. The service worker receives a share and keeps
 * it here, so sharing works offline; the app takes it at its next start.
 * A database of its own, so the service worker never opens the notes'.
 * Runs in pages and in the service worker.
 */

const DB_NAME = "a4-notes-shares";
const STORE = "shares";

export type SharedFile = { name: string; type: string; bytes: ArrayBuffer };

/** One share, under the id its note gets, so taking it twice makes one note. */
export type Share = {
  noteId: string;
  /** When it was shared, in milliseconds. */
  sharedAt: number;
  title: string;
  text: string;
  url: string;
  files: SharedFile[];
};

function open(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const request = indexedDB.open(DB_NAME, 1);
    request.onupgradeneeded = () => request.result.createObjectStore(STORE, { keyPath: "noteId" });
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error);
  });
}

async function run<T>(mode: IDBTransactionMode, act: (store: IDBObjectStore) => IDBRequest<T>): Promise<T> {
  const db = await open();
  try {
    return await new Promise<T>((resolve, reject) => {
      const tx = db.transaction(STORE, mode);
      const request = act(tx.objectStore(STORE));
      tx.oncomplete = () => resolve(request.result);
      tx.onerror = () => reject(tx.error);
      tx.onabort = () => reject(tx.error);
    });
  } finally {
    db.close();
  }
}

export async function keepShare(share: Share): Promise<void> {
  await run("readwrite", (s) => s.put(share));
}

/** The shares waiting for their notes, oldest first. */
export async function waitingShares(): Promise<Share[]> {
  const shares = await run("readonly", (s) => s.getAll() as IDBRequest<Share[]>);
  return shares.sort((a, b) => a.sharedAt - b.sharedAt);
}

export async function dropShare(noteId: string): Promise<void> {
  await run("readwrite", (s) => s.delete(noteId));
}
