import { addEntry, colorAt, countColor, expect, imageColor, test } from "./fixtures";

// The curator stylesheet's --portal-map-marker.
const markerColor = [0xc9, 0x2a, 0x2a];

test("a curator adds and moves an entry's points on a map", async ({ page }) => {
  const path = (await addEntry(page, "Museums on an island", "")).replace("/works/", "/curate/entries/");
  await page.goto(path);
  const field = page.getByLabel("Locations");
  const map = page.getByRole("region", { name: "Map" });
  const add = page.getByRole("button", { name: "Add a point" });
  const moves = page.getByRole("button", { name: /^Move \S/ }).and(page.locator(".map-move"));
  await map.scrollIntoViewIfNeeded();
  const { width, height } = (await map.boundingBox())!;
  const middle = { x: width / 2, y: height / 2 };

  // An entry without a location starts with the world, in its tiles.
  await expect.poll(() => countColor(page, imageColor)).toBeGreaterThan(0);
  await expect(moves).toHaveCount(0);
  await add.click();
  await map.click({ position: middle });
  await expect(field).toHaveValue(/^-?0(\.\d+)?, -?0(\.\d+)?$/);
  await expect(add).toHaveAttribute("aria-pressed", "false");
  await expect.poll(() => colorAt(page, middle.x, middle.y)).toEqual(markerColor);

  // The map follows the field, where a curator may still type or paste.
  await field.fill("34.445, 133.9911 Museum");
  await field.blur();
  await expect(moves).toHaveText(["Move Museum"]);
  await expect.poll(() => colorAt(page, middle.x, middle.y)).toEqual(markerColor);

  // Another point leaves the first alone; a moved one keeps its label.
  await add.click();
  await map.click({ position: { x: middle.x + 100, y: middle.y } });
  await expect(field).toHaveValue(/^34\.445, 133\.9911 Museum\n34\.44\d+, 133\.99\d+$/);
  await expect(moves).toHaveCount(2);
  await moves.first().click();
  await map.click({ position: { x: middle.x - 100, y: middle.y } });
  await expect(field).toHaveValue(/^34\.44\d+, 133\.99\d* Museum\n34\.44\d+, 133\.99\d+$/);
  await expect(field).not.toHaveValue(/133\.9911 Museum/);

  // The page fits a phone.
  const desktop = page.viewportSize()!;
  await page.setViewportSize({ width: 375, height: 812 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(375);
  await page.setViewportSize(desktop);

  const placed = await field.inputValue();
  await page.getByRole("button", { name: "Save entry" }).click();
  await page.waitForLoadState();
  await page.goto(path);
  await expect(field).toHaveValue(placed);
});

test.describe("without scripts", () => {
  test.use({ javaScriptEnabled: false });
  test("an entry's points are typed", async ({ page }) => {
    const path = (await addEntry(page, "A work typed in", "34.445, 133.9911")).replace("/works/", "/curate/entries/");
    await page.goto(path);
    await expect(page.getByLabel("Locations")).toHaveValue("34.445, 133.9911");
    await expect(page.getByRole("button", { name: "Add a point" })).toBeHidden();
    await expect(page.locator(".map")).toBeHidden();
  });
});
