/**
 * Mints a new actor id for one client: one app session, as one browser tab
 * from its load until it closes or reloads.
 *
 * Actor ids are never stored and never reused. Operations are identified by
 * actor and Lamport clock, and every client keeps clocks of its own. Two tabs
 * that shared a stored actor id, or a session that reused one after its
 * clocks were lost, made different operations with the same identity, and the
 * sync server dropped all but the first.
 */
export function createActorId() {
  return `actor-${crypto.randomUUID()}`;
}

/**
 * Basic Lamport clock implementation with a simple API for CRDT operations.
 */
export class LamportClock {
  time: number;

  constructor(initialTime = 0) {
    this.time =
      Number.isFinite(initialTime) && initialTime > 0
        ? Math.floor(initialTime)
        : 0;
  }

  /**
   * Returns the current Lamport time.
   */
  value() {
    return this.time;
  }

  /**
   * Advances the clock in response to a local event, optionally observing a remote timestamp.
   * @param {number} [remoteTime]
   */
  tick(remoteTime?: number | null) {
    const remote =
      typeof remoteTime === "number" && Number.isFinite(remoteTime)
        ? remoteTime
        : 0;
    this.time = Math.max(this.time, Math.floor(remote)) + 1;
    return this.time;
  }

  /**
   * Merges a remote Lamport time into this clock without creating a new event.
   * @param {number} remoteTime
   */
  merge(remoteTime?: number | null) {
    if (typeof remoteTime !== "number" || !Number.isFinite(remoteTime)) {
      return this.time;
    }
    const candidate = Math.floor(remoteTime);
    if (candidate > this.time) {
      this.time = candidate;
    }
    return this.time;
  }
}
