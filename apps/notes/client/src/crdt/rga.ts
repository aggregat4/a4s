/**
 * The sequence CRDT that holds the text of one note.
 * Binding contract: apps/notes/specs/rga-spec.md. Pure logic: this module
 * must not import DOM, IndexedDB, network or editor code.
 */

export type ElementId = { actorId: string; sequence: number };

export const ROOT_ID: ElementId = { actorId: "", sequence: 0 };

function isRoot(id: ElementId): boolean {
  return id.actorId === "" && id.sequence === 0;
}

export type InsertOperation = {
  type: "insert";
  actorId: string;
  sequenceStart: number;
  after?: ElementId | null;
  text: string;
  lamport: number;
};

export type DeleteOperation = {
  type: "delete";
  actorId: string;
  sequence: number;
  targets: ElementId[];
  lamport: number;
};

export type Operation = InsertOperation | DeleteOperation;

/** @internal Exported for its unit tests. The id an operation is known by: "actor:sequence". */
export function operationId(op: Operation): string {
  return op.type === "insert" ? `${op.actorId}:${op.sequenceStart}` : `${op.actorId}:${op.sequence}`;
}

export type Element = {
  id: ElementId;
  after: ElementId;
  value: string;
  lamport: number;
  deleted: boolean;
};

/** [actor, sequence, afterActor, afterSequence, text, lamport, lamportStep, deleted] */
type Run = [number, number, number, number, string, number, number, 0 | 1];

export type RgaState = {
  format: 1;
  lamport: number;
  actors: string[];
  runs: Run[];
  deletedIds: [number, number][];
  pending: InsertOperation[];
};

type Node = Element & {
  children?: Node | Node[];
  offset?: number;
  offsetRevision?: number;
};

function key(id: ElementId): string {
  return `${id.actorId}\u0000${id.sequence}`;
}

function keyToId(k: string): ElementId {
  const i = k.indexOf("\u0000");
  return { actorId: k.slice(0, i), sequence: Number(k.slice(i + 1)) };
}

function sameId(a: ElementId, b: ElementId): boolean {
  return a.actorId === b.actorId && a.sequence === b.sequence;
}

function compareStrings(a: string, b: string): number {
  return a < b ? -1 : a > b ? 1 : 0;
}

/** Sibling order (spec §1): lamport descending, then actor id descending. */
function siblingCompare(a: Element, b: Element): number {
  if (a.lamport !== b.lamport) return b.lamport - a.lamport;
  return compareStrings(b.id.actorId, a.id.actorId);
}

function copyInsert(op: InsertOperation): InsertOperation {
  const copy: InsertOperation = {
    type: "insert",
    actorId: op.actorId,
    sequenceStart: op.sequenceStart,
    text: op.text,
    lamport: op.lamport,
  };
  if (op.after && !isRoot(op.after)) copy.after = { ...op.after };
  return copy;
}

export class RgaDocument {
  private nextSequence = 1;
  private maxLamport = 0;
  private readonly nodes = new Map<string, Node>();
  // Most text is a chain where each element has one child, so a single child
  // is stored without an array.
  private rootChildren: Node | Node[] | undefined;
  private readonly deletedIds = new Set<string>();
  private readonly appliedDeletes = new Set<string>();
  private pending: InsertOperation[] = [];
  private textCache: string | null = null;
  private visibleCache: Node[] | null = null;
  private visibleRevision = 0;

  constructor(private readonly actorId: string) {}

  insert(after: ElementId, text: string): InsertOperation {
    const op: InsertOperation = {
      type: "insert",
      actorId: this.actorId,
      sequenceStart: this.nextSequence,
      text,
      lamport: this.maxLamport + 1,
    };
    if (!isRoot(after)) op.after = { ...after };
    this.nextSequence += Array.from(text).length;
    this.apply(op);
    return op;
  }

  delete(targets: ElementId[]): DeleteOperation {
    const op: DeleteOperation = {
      type: "delete",
      actorId: this.actorId,
      sequence: this.nextSequence,
      targets: targets.map((t) => ({ ...t })),
      lamport: this.maxLamport + 1,
    };
    this.nextSequence += 1;
    this.apply(op);
    return op;
  }

  applyRemote(op: Operation): void {
    this.apply(op);
  }

  visibleText(): string {
    if (this.textCache === null) {
      this.textCache = this.visible()
        .map((n) => n.value)
        .join("");
    }
    return this.textCache;
  }

  /** Changes whenever the visible text changes. */
  revision(): number {
    return this.visibleRevision;
  }

  elements(): Element[] {
    const out: Element[] = [];
    for (const n of this.walk()) {
      out.push({ id: { ...n.id }, after: { ...n.after }, value: n.value, lamport: n.lamport, deleted: n.deleted });
    }
    return out;
  }

  elementAtOffset(offset: number): ElementId | null {
    const n = offset >= 0 ? this.visible()[offset] : undefined;
    return n ? { ...n.id } : null;
  }

  offsetOfElement(id: ElementId): number | null {
    const n = this.nodes.get(key(id));
    if (!n || n.deleted) return null;
    this.visible();
    return n.offsetRevision === this.visibleRevision ? (n.offset ?? null) : null;
  }

  hasElement(id: ElementId): boolean {
    return this.nodes.has(key(id));
  }

  lamport(): number {
    return this.maxLamport;
  }

  pendingCount(): number {
    return this.pending.length;
  }

  exportState(): RgaState {
    const actors: string[] = [];
    const index = new Map<string, number>();
    const actor = (a: string): number => {
      let i = index.get(a);
      if (i === undefined) {
        i = actors.length;
        index.set(a, i);
        actors.push(a);
      }
      return i;
    };
    const runs: Run[] = [];
    let prev: Node | undefined;
    let run: Run | undefined;
    let runLength = 0;
    let text: string[] = [];
    const flush = () => {
      if (run) run[4] = text.join("");
    };
    for (const n of this.walk()) {
      if (prev && run && continuesRun(prev, n, run[6], runLength)) {
        if (runLength === 1) run[6] = n.lamport - prev.lamport;
        text.push(n.value);
        runLength++;
        prev = n;
        continue;
      }
      flush();
      // The run's actor is listed before its anchor's, as in Go.
      const first = actor(n.id.actorId);
      const afterActor = isRoot(n.after) ? -1 : actor(n.after.actorId);
      run = [first, n.id.sequence, afterActor, isRoot(n.after) ? 0 : n.after.sequence, "", n.lamport, 0, n.deleted ? 1 : 0];
      runs.push(run);
      text = [n.value];
      runLength = 1;
      prev = n;
    }
    flush();
    const missing = [...this.deletedIds]
      .filter((k) => !this.nodes.has(k))
      .map(keyToId)
      .sort((a, b) => compareStrings(a.actorId, b.actorId) || a.sequence - b.sequence);
    const deletedIds = missing.map((id): [number, number] => [actor(id.actorId), id.sequence]);
    const pending = this.pending
      .map(copyInsert)
      .sort((a, b) => compareStrings(a.actorId, b.actorId) || a.sequenceStart - b.sequenceStart);
    return { format: 1, lamport: this.maxLamport, actors, runs, deletedIds, pending };
  }

  /**
   * The sequence number the next local op starts at. A session that loads a
   * note again passes it back to loadState, since the saved state does not
   * record the sequence numbers of the session's deletes.
   */
  nextSequenceNumber(): number {
    return this.nextSequence;
  }

  /**
   * Continues local ops at `next` or later: another document of the same
   * actor made ops up to there, which this one may merge.
   */
  continueFrom(next: number): void {
    this.nextSequence = Math.max(this.nextSequence, next);
  }

  /**
   * Rebuilds a document from its saved form. `nextSequence` continues a
   * session's numbering; it is raised past the actor's elements in the
   * state. Throws on an invalid state.
   */
  static loadState(actorId: string, s: RgaState, nextSequence = 1): RgaDocument {
    if (s.format !== 1) throw new Error(`rga state: unsupported format ${String(s.format)}`);
    const doc = new RgaDocument(actorId);
    doc.nextSequence = Math.max(1, nextSequence);
    doc.maxLamport = s.lamport;
    const resolve = (a: number, sequence: number): ElementId => {
      if (a === -1) return ROOT_ID;
      const actor = s.actors[a];
      if (!Number.isInteger(a) || actor === undefined) throw new Error(`rga state: actor index ${a} out of range`);
      return { actorId: actor, sequence };
    };
    for (const [a, sequence, afterActor, afterSequence, text, lamport, step, deleted] of s.runs) {
      const first = resolve(a, sequence);
      if (isRoot(first)) throw new Error("rga state: a run cannot start at the root");
      if (typeof text !== "string" || text === "") throw new Error("rga state: run text must not be empty");
      let after = resolve(afterActor, afterSequence);
      let i = 0;
      for (const value of text) {
        const id = { actorId: first.actorId, sequence: first.sequence + i };
        const n: Node = { id, after, value, lamport: lamport + i * step, deleted: deleted === 1 };
        doc.nodes.set(key(id), n);
        if (n.deleted) doc.deletedIds.add(key(id));
        doc.maxLamport = Math.max(doc.maxLamport, n.lamport);
        if (id.actorId === actorId) doc.nextSequence = Math.max(doc.nextSequence, id.sequence + 1);
        after = id;
        i++;
      }
    }
    // Link children only once all nodes exist: runs may come in any order.
    for (const n of doc.nodes.values()) doc.addChild(n.after, n);
    for (const [a, sequence] of s.deletedIds) {
      const id = resolve(a, sequence);
      if (!isRoot(id)) doc.deletedIds.add(key(id));
    }
    for (const op of s.pending) {
      doc.pending.push(copyInsert(op));
      doc.maxLamport = Math.max(doc.maxLamport, op.lamport);
      if (op.actorId === actorId) {
        doc.nextSequence = Math.max(doc.nextSequence, op.sequenceStart + Array.from(op.text).length);
      }
    }
    return doc;
  }

  /**
   * Merges a saved state into this document, as if every operation that made
   * it had been applied here (spec §4). The document keeps its actor and
   * counters, so ops it creates afterwards still have fresh ids. Throws,
   * changing nothing, on an invalid state.
   */
  mergeState(s: RgaState): void {
    const other = RgaDocument.loadState("", s);
    const added: Node[] = [];
    for (const n of other.nodes.values()) {
      if (this.nodes.has(key(n.id))) continue;
      added.push({ id: n.id, after: n.after, value: n.value, lamport: n.lamport, deleted: n.deleted });
    }
    for (const n of added) {
      if (!isRoot(n.after) && !this.nodes.has(key(n.after)) && !other.nodes.has(key(n.after))) {
        throw new Error("rga state: an element's anchor is missing");
      }
    }
    let visibleChange = false;
    for (const n of added) {
      if (this.deletedIds.has(key(n.id))) n.deleted = true;
      this.nodes.set(key(n.id), n);
      if (!n.deleted) visibleChange = true;
    }
    for (const n of added) this.addChild(n.after, n);
    for (const k of other.deletedIds) {
      this.deletedIds.add(k);
      const n = this.nodes.get(k);
      if (n && !n.deleted) {
        n.deleted = true;
        visibleChange = true;
      }
    }
    if (visibleChange || added.length > 0) this.changed();
    this.maxLamport = Math.max(this.maxLamport, other.maxLamport);
    for (const op of other.pending) this.apply(op);
    this.drainPending();
  }

  private visible(): Node[] {
    if (this.visibleCache === null) {
      const visible: Node[] = [];
      for (const n of this.walk()) {
        if (n.deleted) continue;
        n.offset = visible.length;
        n.offsetRevision = this.visibleRevision;
        visible.push(n);
      }
      this.visibleCache = visible;
    }
    return this.visibleCache;
  }

  private changed(): void {
    this.textCache = null;
    this.visibleCache = null;
    this.visibleRevision++;
  }

  private apply(op: Operation): void {
    if (op.type === "insert") this.applyInsert(op);
    else if (op.type === "delete") this.applyDelete(op);
    else return;
    this.maxLamport = Math.max(this.maxLamport, op.lamport);
    this.drainPending();
  }

  private applyInsert(op: InsertOperation): void {
    const values = Array.from(op.text);
    if (values.length === 0) return;
    if (this.nodes.has(key({ actorId: op.actorId, sequence: op.sequenceStart }))) return;
    const anchor = op.after ?? ROOT_ID;
    if (!isRoot(anchor) && !this.nodes.has(key(anchor))) {
      if (!this.pending.some((p) => operationId(p) === operationId(op))) this.pending.push(copyInsert(op));
      return;
    }
    let after = isRoot(anchor) ? ROOT_ID : { ...anchor };
    let visibleChange = false;
    values.forEach((value, i) => {
      const id = { actorId: op.actorId, sequence: op.sequenceStart + i };
      const n: Node = { id, after, value, lamport: op.lamport, deleted: this.deletedIds.has(key(id)) };
      if (!n.deleted) visibleChange = true;
      this.nodes.set(key(id), n);
      this.addChild(after, n);
      after = id;
    });
    if (visibleChange) this.changed();
  }

  private applyDelete(op: DeleteOperation): void {
    const opKey = `${op.actorId}\u0000${op.sequence}`;
    if (this.appliedDeletes.has(opKey)) return;
    this.appliedDeletes.add(opKey);
    let visibleChange = false;
    for (const t of op.targets) {
      if (isRoot(t)) continue;
      this.deletedIds.add(key(t));
      const n = this.nodes.get(key(t));
      if (n && !n.deleted) {
        n.deleted = true;
        visibleChange = true;
      }
    }
    if (visibleChange) this.changed();
  }

  private drainPending(): void {
    while (this.pending.length > 0) {
      const ready = this.pending.filter((op) => !op.after || isRoot(op.after) || this.nodes.has(key(op.after)));
      if (ready.length === 0) return;
      this.pending = this.pending.filter((op) => !ready.includes(op));
      for (const op of ready) this.applyInsert(op);
    }
  }

  private addChild(parent: ElementId, n: Node): void {
    const parentNode = isRoot(parent) ? undefined : this.nodes.get(key(parent));
    const existing = parentNode ? parentNode.children : this.rootChildren;
    let next: Node | Node[];
    if (!existing) {
      next = n;
    } else if (!Array.isArray(existing)) {
      next = siblingCompare(existing, n) <= 0 ? [existing, n] : [n, existing];
    } else {
      let lo = 0;
      let hi = existing.length;
      while (lo < hi) {
        const mid = (lo + hi) >> 1;
        if (siblingCompare(existing[mid], n) <= 0) lo = mid + 1;
        else hi = mid;
      }
      existing.splice(lo, 0, n);
      next = existing;
    }
    if (parentNode) parentNode.children = next;
    else this.rootChildren = next;
  }

  /** Canonical order (spec §1), iterative so long chains cannot overflow the stack. */
  private *walk(): Generator<Node> {
    const stack: Node[] = [];
    const push = (children: Node | Node[] | undefined) => {
      if (!children) return;
      if (Array.isArray(children)) {
        for (let i = children.length - 1; i >= 0; i--) stack.push(children[i]);
      } else {
        stack.push(children);
      }
    };
    push(this.rootChildren);
    while (stack.length > 0) {
      const n = stack.pop()!;
      yield n;
      push(n.children);
    }
  }
}

/** Whether n extends the run that ends with prev (spec §4). */
function continuesRun(prev: Node, n: Node, step: number, runLength: number): boolean {
  if (!sameId(n.after, prev.id) || n.id.actorId !== prev.id.actorId || n.id.sequence !== prev.id.sequence + 1) return false;
  if (n.deleted !== prev.deleted) return false;
  const d = n.lamport - prev.lamport;
  return runLength === 1 ? d === 0 || d === 1 : d === step;
}
