import { addEntry, colorAt, countColor, expect, labelColor, markerColor, test, waterColor } from "./fixtures";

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

test("names on the map make way for the markers", async ({ page }) => {
  // The test tiles have a town in the middle of each. At zoom 14, this is
  // the middle of one in Osaka.
  const middle = (tile: number) => (tile + 0.5) / 2 ** 14;
  const longitude = middle(14360) * 360 - 180;
  const latitude = Math.atan(Math.sinh(Math.PI * (1 - 2 * middle(6505)))) * 180 / Math.PI;
  const shown = async (place: string) => {
    await page.goto(await addEntry(page, `A work at ${place}`, place));
    await page.getByRole("region", { name: "Map" }).scrollIntoViewIfNeeded();
    await expect.poll(() => countColor(page, markerColor)).toBeGreaterThan(0);
    await expect.poll(() => countColor(page, waterColor)).toBeGreaterThan(0);
  };
  await shown(`${latitude + 0.0005}, ${longitude}`);
  await expect.poll(() => countColor(page, labelColor)).toBeGreaterThan(0);
  await shown(`${latitude}, ${longitude}`);
  await expect.poll(() => countColor(page, labelColor)).toBe(0);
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

test.describe("on a phone", () => {
  test.use({ viewport: { width: 375, height: 667 }, isMobile: true, hasTouch: true });
  test("a swipe scrolls past the map, and moves it once it was tapped", async ({ page }) => {
    await page.goto(await addEntry(page, "A work on a phone", "34.8186, 135.5372", "A paragraph.\n\n".repeat(20)));
    const map = page.getByRole("region", { name: "Map" });
    await map.scrollIntoViewIfNeeded();
    const box = (await map.boundingBox())!;
    const middle = { x: box.width / 2, y: box.height / 2 };
    await expect.poll(() => colorAt(page, middle.x, middle.y)).toEqual(markerColor);

    const input = await page.context().newCDPSession(page);
    // A swipe down by 80 pixels, which scrolls a page up.
    const swipe = async () => {
      const { x, y } = (await map.boundingBox())!;
      const touch = (type: string, dy: number) => input.send("Input.dispatchTouchEvent", {
        type: type as "touchMove",
        touchPoints: type === "touchEnd" ? [] : [{ x: x + 100, y: y + 60 + dy }],
      });
      await touch("touchStart", 0);
      for (let dy = 10; dy <= 80; dy += 10) await touch("touchMove", dy);
      await touch("touchEnd", 0);
    };
    const scrolled = () => page.evaluate(() => scrollY);

    const start = await scrolled();
    await swipe();
    await expect.poll(scrolled).toBeLessThan(start);
    expect(await colorAt(page, middle.x, middle.y)).toEqual(markerColor);

    await map.tap({ position: { x: 100, y: 60 } });
    const before = await scrolled();
    await swipe();
    await expect.poll(() => colorAt(page, middle.x, middle.y)).not.toEqual(markerColor);
    expect(await scrolled()).toBe(before);
  });
});
