import { compareWrites } from "./ordered-set-crdt.js";
import type {
  EntryVersions,
  ListState,
  OrderedSetEntry,
  RegistryState,
  Version,
} from "../../types/domain.js";

/*
  Merges two saved states of the same ordered set, as two tabs of one browser
  save them. Each part of an item (its position, whether it exists, and each
  field) keeps the write that wins it, which is what applying both states'
  operations would leave. Saving in any order, or twice, loses nothing.

  Parts that tie were set by the same write on both sides, except parts saved
  before items had versions; for those `mine` is kept.
*/

const NO_WRITE: Version = { clock: 0, actor: "" };

type State<TData> = { clock: number; entries: Array<OrderedSetEntry<TData>> };

function versionOf(version: Version | undefined): Version {
  return version ?? NO_WRITE;
}

/** Whether the write `theirs` wins over `mine`. */
function theirsWins(theirs: Version | undefined, mine: Version | undefined) {
  const a = versionOf(theirs);
  const b = versionOf(mine);
  return compareWrites(a.clock, a.actor, b.clock, b.actor) > 0;
}

function mergeEntry<TData>(
  theirs: OrderedSetEntry<TData>,
  mine: OrderedSetEntry<TData>
): OrderedSetEntry<TData> {
  const theirVersions = theirs.versions;
  const myVersions = mine.versions;
  const positionFromTheirs = theirsWins(theirVersions?.position, myVersions?.position);
  const existenceFromTheirs = theirsWins(theirVersions?.existence, myVersions?.existence);
  const data: Record<string, unknown> = { ...(mine.data as Record<string, unknown>) };
  const fields: Record<string, Version> = { ...(myVersions?.fields ?? {}) };
  const theirData = theirs.data as Record<string, unknown>;
  for (const field of Object.keys(theirData ?? {})) {
    const theirField = theirVersions?.fields?.[field];
    if (!(field in data) || theirsWins(theirField, fields[field])) {
      data[field] = theirData[field];
      fields[field] = { ...versionOf(theirField) };
    }
  }
  const versions: EntryVersions = {
    position: { ...versionOf(positionFromTheirs ? theirVersions?.position : myVersions?.position) },
    existence: {
      ...versionOf(existenceFromTheirs ? theirVersions?.existence : myVersions?.existence),
    },
    fields,
  };
  return {
    id: mine.id,
    pos: positionFromTheirs ? theirs.pos : mine.pos,
    data: data as TData,
    versions,
    deletedAt: (existenceFromTheirs ? theirs.deletedAt : mine.deletedAt) ?? null,
  };
}

function mergeOrderedSets<TData>(theirs: State<TData>, mine: State<TData>): State<TData> {
  const merged = new Map<string, OrderedSetEntry<TData>>();
  for (const entry of mine.entries ?? []) merged.set(entry.id, entry);
  for (const entry of theirs.entries ?? []) {
    const own = merged.get(entry.id);
    merged.set(entry.id, own ? mergeEntry(entry, own) : entry);
  }
  return {
    clock: Math.max(theirs.clock ?? 0, mine.clock ?? 0),
    entries: Array.from(merged.values()),
  };
}

/** The registry state that holds both `theirs` and `mine`. */
export function mergeRegistryStates(
  theirs: RegistryState | null,
  mine: RegistryState
): RegistryState {
  if (!theirs) return mine;
  return { ...mine, ...mergeOrderedSets(theirs, mine) };
}

/**
 * The list state that holds both `theirs` and `mine`. The title is the one
 * renamed last, by Lamport clock.
 */
export function mergeListStates(theirs: ListState | null, mine: ListState): ListState {
  if (!theirs) return mine;
  const theirTitleAt = theirs.titleUpdatedAt ?? 0;
  const myTitleAt = mine.titleUpdatedAt ?? 0;
  const titleFromTheirs = theirTitleAt > myTitleAt;
  return {
    ...mine,
    ...mergeOrderedSets(theirs, mine),
    title: titleFromTheirs ? theirs.title : mine.title,
    titleUpdatedAt: titleFromTheirs ? theirTitleAt : myTitleAt,
  };
}
