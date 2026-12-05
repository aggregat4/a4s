import test from "node:test";
import assert from "node:assert/strict";
import { needsHomeScreenHint } from "../../../src/app/install.js";

const iPhone = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1";
const iPadOS = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15";
const android = "Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0 Mobile Safari/537.36";

test("iPhone and iPad tabs get the Home Screen hint, the installed app does not", () => {
  assert.equal(needsHomeScreenHint({ userAgent: iPhone, maxTouchPoints: 5, standalone: false }), true);
  assert.equal(needsHomeScreenHint({ userAgent: iPadOS, maxTouchPoints: 5, standalone: false }), true);
  assert.equal(needsHomeScreenHint({ userAgent: iPhone, maxTouchPoints: 5, standalone: true }), false);
});

test("other devices do not get it", () => {
  // A Mac has no touch screen.
  assert.equal(needsHomeScreenHint({ userAgent: iPadOS, maxTouchPoints: 0, standalone: false }), false);
  assert.equal(needsHomeScreenHint({ userAgent: android, maxTouchPoints: 5, standalone: false }), false);
});
