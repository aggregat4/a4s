import { addEntry, colorAt, expect, markerColor, test } from "./fixtures";

test("an entry's map shows its location", async ({ page, tiles, baseURL }) => {
  const path = await addEntry(page, "Church of the Light", "34.8186, 135.5372");
  await page.goto(path);
  const map = page.getByRole("region", { name: "Map" });
  await map.scrollIntoViewIfNeeded();

  // The map is centred on the only location.
  const box = (await map.boundingBox())!;
  await expect.poll(() => colorAt(page, box.width / 2, box.height / 2)).toEqual(markerColor);
  await expect.poll(() => tiles.referrers.length).toBeGreaterThan(0);
  // The tile server learns which site asks, not which page.
  expect(new Set(tiles.referrers)).toEqual(new Set([`${baseURL}/`]));
  await expect(page.getByRole("link", { name: "© OpenStreetMap" })).toBeVisible();
  await expect(page.getByRole("link", { name: "34.8186, 135.5372" })).toBeVisible();
});

test("a map asks for no tiles until the reader nears it", async ({ page, tiles }) => {
  const path = await addEntry(page, "A work with a long post", "34.8186, 135.5372", "A paragraph.\n\n".repeat(100));
  await page.goto(path);
  // The map's script has run once the observer has reported.
  await page.evaluate(() => new Promise((done) => {
    new IntersectionObserver(done).observe(document.querySelector(".map")!);
  }));
  await expect(page.locator(".map canvas")).toHaveCount(0);
  expect(tiles.referrers).toEqual([]);
  await page.getByRole("region", { name: "Map" }).scrollIntoViewIfNeeded();
  await expect.poll(() => tiles.referrers.length).toBeGreaterThan(0);
});

test.describe("without scripts", () => {
  test.use({ javaScriptEnabled: false });
  test("an entry lists its locations and shows no empty map", async ({ page }) => {
    await page.goto(await addEntry(page, "Two places", "34.8186, 135.5372 Chapel\n34.445, 133.9911 Annex"));
    await expect(page.getByText("Chapel")).toBeVisible();
    await expect(page.getByText("Annex")).toBeVisible();
    await expect(page.locator(".map-frame")).toBeHidden();
  });
});
