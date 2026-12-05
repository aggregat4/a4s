/**
 * The notebook registry CRDT: which notes exist and all note state that is
 * not text. Binding contract: apps/notes/specs/registry-spec.md. Pure logic.
 */

import type { RgaState } from "./rga.js";

export type Metadata = {
  createdAt: string;
  timeZone: string;
  device: string;
  source: "typed" | "share" | "import";
  context: string;
  location?: { latitude: number; longitude: number };
  importedFrom?: { path: string; sha256: string };
};

/** [lamport, actorId]; [0, ""] means never written. */
export type Stamp = [number, string];

type Register<T> = { value: T; stamp: Stamp };

type OpBase = { actorId: string; lamport: number; noteId: string };

export type RegistryOperation =
  | (OpBase & { type: "createNote"; metadata: Metadata })
  | (OpBase & { type: "setNoteDate"; date: string | null })
  | (OpBase & { type: "setFiled"; filed: boolean })
  | (OpBase & { type: "setTrashed"; trashed: boolean })
  | (OpBase & { type: "purgeNote" })
  | (OpBase & { type: "restoreNote"; purgedAtServerSeq: number; metadata: Metadata; state: RgaState });

/** An operation before it has an actor and a Lamport value. */
export type LocalRegistryOperation = RegistryOperation extends infer O ? (O extends RegistryOperation ? Omit<O, "actorId" | "lamport"> : never) : never;

export type NoteEntry = {
  /** null while only register writes for the note have arrived. */
  metadata: Metadata | null;
  origin: Stamp;
  noteDate: Register<string | null>;
  filed: Register<boolean>;
  trashed: Register<boolean>;
};

export type RegistryState = {
  format: 1;
  lamport: number;
  notes: Record<string, NoteEntry>;
  purged: Record<string, Stamp>;
};

const ZERO: Stamp = [0, ""];

function compareStamps(a: Stamp, b: Stamp): number {
  if (a[0] !== b[0]) return a[0] - b[0];
  return a[1] < b[1] ? -1 : a[1] > b[1] ? 1 : 0;
}

function setRegister<T>(r: Register<T>, value: T, stamp: Stamp): void {
  if (compareStamps(stamp, r.stamp) > 0) {
    r.value = value;
    r.stamp = stamp;
  }
}

function emptyEntry(): NoteEntry {
  return {
    metadata: null,
    origin: ZERO,
    noteDate: { value: null, stamp: ZERO },
    filed: { value: false, stamp: ZERO },
    trashed: { value: false, stamp: ZERO },
  };
}

function copyEntry(e: NoteEntry): NoteEntry {
  return structuredClone(e);
}

export class Registry {
  private maxLamport = 0;
  private readonly notes = new Map<string, NoteEntry>();
  private readonly purged = new Map<string, Stamp>();

  constructor(private readonly actorId: string) {}

  /** Creates a local operation, applies it and returns it. */
  local(op: LocalRegistryOperation): RegistryOperation {
    const full = { ...op, actorId: this.actorId, lamport: this.maxLamport + 1 } as RegistryOperation;
    this.apply(full);
    return full;
  }

  /** Applies an operation, local or remote. Idempotent. */
  apply(op: RegistryOperation): void {
    this.maxLamport = Math.max(this.maxLamport, op.lamport);
    const stamp: Stamp = [op.lamport, op.actorId];
    const purge = this.purged.get(op.noteId);
    if (purge) {
      if (op.type !== "restoreNote" || compareStamps(stamp, purge) <= 0) {
        if (op.type === "purgeNote" && compareStamps(stamp, purge) > 0) this.purged.set(op.noteId, stamp);
        return;
      }
    }
    switch (op.type) {
      case "createNote": {
        const n = this.entry(op.noteId);
        if (n.metadata === null || compareStamps(stamp, n.origin) < 0) {
          n.metadata = structuredClone(op.metadata);
          n.origin = stamp;
        }
        break;
      }
      case "setNoteDate":
        setRegister(this.entry(op.noteId).noteDate, op.date, stamp);
        break;
      case "setFiled":
        setRegister(this.entry(op.noteId).filed, op.filed, stamp);
        break;
      case "setTrashed":
        setRegister(this.entry(op.noteId).trashed, op.trashed, stamp);
        break;
      case "purgeNote": {
        const n = this.notes.get(op.noteId);
        if (n && n.metadata !== null && compareStamps(stamp, n.origin) <= 0) return;
        this.notes.delete(op.noteId);
        this.purged.set(op.noteId, stamp);
        break;
      }
      case "restoreNote": {
        this.purged.delete(op.noteId);
        const n = emptyEntry();
        n.metadata = structuredClone(op.metadata);
        n.origin = stamp;
        n.trashed = { value: true, stamp };
        this.notes.set(op.noteId, n);
        break;
      }
    }
  }

  /**
   * Merges a saved state into this registry, as if the operations that made
   * it had been applied here: a device takes in a server snapshot this way
   * (notes-spec §5.2). Throws, changing nothing, on an invalid state.
   */
  mergeState(s: RegistryState): void {
    const other = Registry.loadState(this.actorId, s);
    for (const [noteId, [lamport, actorId]] of other.purged) this.apply({ type: "purgeNote", noteId, actorId, lamport });
    for (const [id, n] of other.notes) {
      const purge = this.purged.get(id);
      if (purge) {
        // Only a note restored after the purge outlives it.
        if (n.metadata === null || compareStamps(n.origin, purge) <= 0) continue;
        this.purged.delete(id);
        this.notes.set(id, copyEntry(n));
        continue;
      }
      const e = this.entry(id);
      if (n.metadata !== null && (e.metadata === null || compareStamps(n.origin, e.origin) < 0)) {
        e.metadata = structuredClone(n.metadata);
        e.origin = [...n.origin];
      }
      setRegister(e.noteDate, n.noteDate.value, n.noteDate.stamp);
      setRegister(e.filed, n.filed.value, n.filed.stamp);
      setRegister(e.trashed, n.trashed.value, n.trashed.stamp);
    }
    this.maxLamport = Math.max(this.maxLamport, other.maxLamport);
  }

  /** The state of a created note. */
  note(id: string): NoteEntry | undefined {
    const n = this.notes.get(id);
    return n && n.metadata !== null ? copyEntry(n) : undefined;
  }

  noteIds(): string[] {
    return [...this.notes].filter(([, n]) => n.metadata !== null).map(([id]) => id).sort();
  }

  isPurged(id: string): boolean {
    return this.purged.has(id);
  }

  lamport(): number {
    return this.maxLamport;
  }

  exportState(): RegistryState {
    const notes: Record<string, NoteEntry> = {};
    for (const id of [...this.notes.keys()].sort()) notes[id] = copyEntry(this.notes.get(id)!);
    const purged: Record<string, Stamp> = {};
    for (const id of [...this.purged.keys()].sort()) purged[id] = [...this.purged.get(id)!];
    return { format: 1, lamport: this.maxLamport, notes, purged };
  }

  static loadState(actorId: string, s: RegistryState): Registry {
    if (s.format !== 1) throw new Error(`registry state: unsupported format ${String(s.format)}`);
    const r = new Registry(actorId);
    r.maxLamport = s.lamport;
    for (const [id, n] of Object.entries(s.notes)) {
      if (!n) throw new Error(`registry state: note ${id} is null`);
      r.notes.set(id, copyEntry(n));
      for (const st of [n.origin, n.noteDate.stamp, n.filed.stamp, n.trashed.stamp]) {
        r.maxLamport = Math.max(r.maxLamport, st[0]);
      }
    }
    for (const [id, st] of Object.entries(s.purged)) {
      r.purged.set(id, [...st]);
      r.maxLamport = Math.max(r.maxLamport, st[0]);
    }
    return r;
  }

  private entry(id: string): NoteEntry {
    let n = this.notes.get(id);
    if (!n) {
      n = emptyEntry();
      this.notes.set(id, n);
    }
    return n;
  }
}
