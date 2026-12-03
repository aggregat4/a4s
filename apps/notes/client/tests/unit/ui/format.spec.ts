import { test } from "node:test";
import assert from "node:assert/strict";
import { contextLabel, dateLabel, dateTimeLabel, dayLabel, monthLabel, timeLabel } from "../../../src/ui/format.js";

// Labels show the timestamp's own wall-clock time, in the zone it was
// written in, whatever the zone of the machine running the test. Punctuation
// differs between ICU versions, so the tests check the parts.
const late = "2026-11-03T23:30:00-08:00";

test("labels use the zone the note was captured in", () => {
  assert.match(dayLabel(late, "en-GB"), /^Tuesday,? 3 November 2026$/);
  assert.equal(monthLabel(late, "en-GB"), "November 2026");
  assert.equal(dateLabel(late, "en-GB"), "3 Nov 2026");
  assert.equal(timeLabel(late, "en-GB"), "23:30");
  assert.match(dateTimeLabel("2026-01-02T08:05:00+01:00", "en-GB"), /^Fri,? 2 Jan 2026,? 08:05$/);
});

test("a day stays the same day across zones", () => {
  assert.match(dayLabel("2026-11-04T00:10:00+09:00", "en-GB"), /^Wednesday,? 4 November 2026$/);
});

test("capture contexts read as places", () => {
  assert.equal(contextLabel("all"), "All notes");
  assert.equal(contextLabel("inbox"), "Inbox");
  assert.equal(contextLabel("search"), "a search");
  assert.equal(contextLabel("tag:house/garden"), "#house/garden");
});
