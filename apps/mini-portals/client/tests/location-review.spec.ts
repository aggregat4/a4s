import { colorAt, countColor, expect, imageColor, test } from "./fixtures";

// The curator stylesheet's --portal-map-marker.
const markerColor = [0xc9, 0x2a, 0x2a];

test("a curator sees each suggested location on a map", async ({ page, tiles, baseURL }) => {
  // Two works that came from Wikidata, and were added without a location.
  await page.goto("/curate/new-entries");
  await page.getByRole("button", { name: "Propose works from Wikidata" }).click();
  const add = page.getByRole("button", { name: "Add entry" });
  await expect(async () => {
    await page.goto("/curate/new-entries");
    await expect(add).toHaveCount(2, { timeout: 100 });
  }).toPass();
  for (const left of [1, 0]) {
    await page.getByLabel("Locations").first().fill("");
    await add.first().click();
    await expect(add).toHaveCount(left);
  }
  await page.goto("/curate/locations");
  await page.getByRole("button", { name: "Look up locations in Wikidata" }).click();
  const rows = page.locator(".location-review tbody tr");
  await expect(async () => {
    await page.goto("/curate/locations");
    await expect(rows).toHaveCount(2, { timeout: 100 });
  }).toPass();

  // The first is on the map at once, in its middle.
  const map = page.getByRole("region", { name: "Map" });
  const { width, height } = (await map.boundingBox())!;
  const first = rows.nth(0).getByRole("button", { name: /^Show/ });
  const second = rows.nth(1).getByRole("button", { name: /^Show/ });
  await expect.poll(() => colorAt(page, width / 2, height / 2)).toEqual(markerColor);
  await expect(first).toHaveAttribute("aria-pressed", "true");
  await expect.poll(() => tiles.urls.length).toBeGreaterThan(0);
  // Its background is the detailed one, whose server learns which portal
  // asks, as OpenStreetMap's policy wants, but not which page.
  expect(tiles.urls.filter((url) => !url.startsWith("https://images.example/17/"))).toEqual([]);
  expect(new Set(tiles.referrers)).toEqual(new Set([`${baseURL}/`]));
  const before = new Set(tiles.urls);

  // Showing the other moves the map there, and adds nothing.
  await second.click();
  await expect(second).toHaveAttribute("aria-pressed", "true");
  await expect(first).toHaveAttribute("aria-pressed", "false");
  await expect.poll(() => tiles.urls.some((url) => !before.has(url))).toBe(true);
  await expect.poll(() => countColor(page, imageColor)).toBeGreaterThan(0);
  await expect.poll(() => colorAt(page, width / 2, height / 2)).toEqual(markerColor);
  await expect(rows).toHaveCount(2);

  // Moving it takes the spot chosen next, and only that click.
  const moved = rows.nth(1).locator("output");
  const move = rows.nth(1).getByRole("button", { name: /^Move/ });
  const undo = rows.nth(1).getByRole("button", { name: /^Undo/ });
  const at = (x: number, y: number) => map.click({ position: { x, y } });
  await at(width / 2 + 50, height / 2);
  // OpenLayers waits 250 ms to tell a click from a double click.
  await page.waitForTimeout(300);
  await move.click();
  await expect(page.getByText("Choose the right spot.")).toBeVisible();
  await expect(moved).toBeEmpty();
  await at(width / 2 + 100, height / 2);
  // 100 pixels at zoom 17, by the latitude.
  await expect(moved).toHaveText(/^Moved (9\d|8\d) m, to /);
  await expect.poll(() => colorAt(page, width / 2 + 100, height / 2)).toEqual(markerColor);
  await expect(move).toHaveAttribute("aria-pressed", "false");
  await undo.click();
  await expect(moved).toBeEmpty();
  await expect(move).toBeFocused();
  await expect.poll(() => colorAt(page, width / 2, height / 2)).toEqual(markerColor);

  // With the keyboard: Escape cancels, and Enter takes the map's middle.
  await move.press("Enter");
  await expect(map).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(move).toHaveAttribute("aria-pressed", "false");
  await move.press("Enter");
  await page.keyboard.press("ArrowRight");
  // The map glides 128 pixels.
  await expect.poll(() => colorAt(page, width / 2 - 128, height / 2)).toEqual(markerColor);
  await page.keyboard.press("Enter");
  await expect(moved).toHaveText(/^Moved 1\d\d m, to /);
  const correction = (await moved.textContent())!.replace(/^.* to /, "");

  // The page fits a phone.
  const desktop = page.viewportSize()!;
  await page.setViewportSize({ width: 375, height: 812 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(375);
  await first.click();
  await expect(first).toHaveAttribute("aria-pressed", "true");
  await page.setViewportSize(desktop);

  // The map stays in sight above the list.
  await page.setViewportSize({ width: 800, height: 400 });
  await rows.nth(1).getByRole("button", { name: /^Reject/ }).scrollIntoViewIfNeeded();
  await expect(map).toBeInViewport({ ratio: 0.9 });

  // Rejecting the other keeps the correction, and adding uses it.
  const entry = await rows.nth(1).getByRole("rowheader").getByRole("link").getAttribute("href");
  await rows.nth(0).getByRole("button", { name: /^Reject/ }).click();
  await expect(rows).toHaveCount(1);
  await expect(rows.locator("output")).toContainText(correction);
  await page.getByRole("button", { name: "Add the checked locations" }).click();
  await expect(rows).toHaveCount(0);
  await page.goto(entry!);
  await expect(page.getByLabel("Locations").first()).toHaveValue(correction);
});
