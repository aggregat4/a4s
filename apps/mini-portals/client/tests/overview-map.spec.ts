import { addEntry, colorAt, expect, markers, test, waterColor } from "./fixtures";

test("the overview map leads to the entries", async ({ page }) => {
  // One in Saint Louis, one in Paris, and two in Osaka that are one marker at first.
  await addEntry(page, "Pulitzer Arts Foundation", "38.6404, -90.2346");
  await addEntry(page, "Bourse de Commerce", "48.8628, 2.3424");
  await addEntry(page, "Church of the Light", "34.8186, 135.5372");
  const house = await addEntry(page, "Azuma House", "34.6137, 135.4922");
  await addEntry(page, "An unbuilt design", "");

  // A narrow screen shows all of them too, and nothing beyond the world's
  // edges: the test tiles have sea up to there.
  const desktop = page.viewportSize()!;
  await page.setViewportSize({ width: 375, height: 812 });
  await page.goto("/map");
  await expect.poll(async () => (await markers(page)).length).toBe(3);
  const { width, height } = (await page.locator(".map").boundingBox())!;
  await expect.poll(() => colorAt(page, width / 2, 1)).toEqual(waterColor);
  await expect.poll(() => colorAt(page, 5, height - 2)).toEqual(waterColor);
  await page.setViewportSize(desktop);

  await page.goto("/");
  await page.getByRole("link", { name: "Map", exact: true }).click();
  // The list has the same entries, for readers who cannot use the map.
  await expect(page.locator(".entry-list .entry-link")).toHaveText(["Azuma House", "Bourse de Commerce", "Church of the Light", "Pulitzer Arts Foundation"]);

  const map = page.getByRole("region", { name: "Map" });
  const popup = map.locator(".map-popup");
  await expect.poll(async () => (await markers(page)).length).toBe(3);
  const [, paris, osaka] = await markers(page);
  await map.click({ position: paris });
  await expect(popup.getByRole("link")).toHaveText("Bourse de Commerce");
  await page.keyboard.press("Escape");
  await expect(popup).toBeHidden();

  // Choosing the marker of several zooms in until they come apart.
  await map.click({ position: osaka });
  await expect(popup).toBeHidden();
  // They have come apart, and the zoom has come to rest, when only two
  // markers stay.
  let last = "";
  await expect.poll(async () => {
    const now = await markers(page);
    const still = JSON.stringify(now) === last;
    last = JSON.stringify(now);
    return still && now.length === 2;
  }).toBe(true);
  const [west] = await markers(page);
  await map.click({ position: west });
  await popup.getByRole("link", { name: "Azuma House" }).click();
  await expect(page).toHaveURL(new RegExp(`${house}/azuma-house$`));
});
