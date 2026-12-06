import test from "node:test";
import assert from "node:assert/strict";
import { onDay, zonedInstant, zonedTimestamp } from "../../../src/shared/time.js";

test("an instant is written with the offset its zone had then", () => {
  assert.equal(zonedTimestamp(Date.UTC(2026, 10, 25, 8, 14, 3), "Europe/Brussels"), "2026-11-25T09:14:03+01:00");
  assert.equal(zonedTimestamp(Date.UTC(2026, 6, 1, 8, 0, 0), "Europe/Brussels"), "2026-07-01T10:00:00+02:00");
  assert.equal(zonedTimestamp(Date.UTC(2026, 0, 1, 3, 0, 0), "America/St_Johns"), "2025-12-31T23:30:00-03:30");
  assert.equal(zonedTimestamp(Date.UTC(2026, 0, 1, 0, 0, 0), "UTC"), "2026-01-01T00:00:00+00:00");
});

test("a wall-clock time in a zone is the instant it names there", () => {
  const wall = (month: number, day: number, hour: number, minute = 0) => ({ year: 2026, month, day, hour, minute, second: 0 });
  assert.equal(zonedInstant(wall(11, 25, 9, 14), "Europe/Brussels"), Date.UTC(2026, 10, 25, 8, 14));
  assert.equal(zonedInstant(wall(7, 1, 10), "Europe/Brussels"), Date.UTC(2026, 6, 1, 8));
  // 02:30 does not exist on 29 March 2026 in Brussels; it moves forward an hour.
  assert.equal(zonedTimestamp(zonedInstant(wall(3, 29, 2, 30), "Europe/Brussels"), "Europe/Brussels"), "2026-03-29T03:30:00+02:00");
});

test("a note date moved to another day keeps its time, with the offset its zone has that day", () => {
  assert.equal(onDay("2026-11-25T09:14:03+01:00", "2026-07-01", "Europe/Brussels"), "2026-07-01T09:14:03+02:00");
  assert.equal(onDay("2026-11-25T23:30:00-03:30", "2026-01-02", "America/St_Johns"), "2026-01-02T23:30:00-03:30");
  assert.equal(onDay("2026-11-25T09:14:03+01:00", "2025-12-31", "Not/A_Zone"), "2025-12-31T09:14:03+01:00");
});
