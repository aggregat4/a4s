/**
 * Light and dark (notes-spec §9): Notes follows the system's color scheme
 * unless the device chose one in Settings.
 */

import { expect, test, type Page } from "./fixtures";
import { openApp } from "./helpers";

const LIGHT = "rgb(245, 245, 245)";
const DARK = "rgb(26, 26, 26)";

function background(page: Page): Promise<string> {
  return page.evaluate(() => getComputedStyle(document.body).backgroundColor);
}

function barColors(page: Page): Promise<string[]> {
  return page.locator('meta[name="theme-color"]').evaluateAll((metas) => metas.map((m) => (m as HTMLMetaElement).content));
}

async function choose(page: Page, label: string): Promise<void> {
  await page.getByRole("button", { name: "Settings" }).click();
  const settings = page.getByRole("dialog", { name: "Settings" });
  await settings.getByRole("group", { name: "Appearance" }).getByRole("radio", { name: label }).check();
  await settings.getByRole("button", { name: "Close" }).click();
}

test("Notes is dark when the system is, until the device chooses light or dark, in every tab", async ({ page, context }) => {
  await page.emulateMedia({ colorScheme: "dark" });
  await openApp(page);
  expect(await background(page)).toBe(DARK);
  await page.getByRole("button", { name: "Settings" }).click();
  await expect(page.getByRole("radio", { name: "As the system" })).toBeChecked();
  await page.getByRole("button", { name: "Close" }).click();

  await choose(page, "Light");
  expect(await background(page)).toBe(LIGHT);
  expect(await barColors(page)).toEqual(["#f5f5f5", "#f5f5f5"]);
  const other = await context.newPage();
  await other.emulateMedia({ colorScheme: "dark" });
  await openApp(other);
  expect(await background(other)).toBe(LIGHT);

  await choose(page, "Dark");
  expect(await background(page)).toBe(DARK);
  await expect.poll(() => background(other)).toBe(DARK);
  await page.emulateMedia({ colorScheme: "light" });
  await page.reload();
  await expect(page.getByRole("searchbox", { name: "Search notes" })).toBeVisible();
  expect(await background(page)).toBe(DARK);

  await choose(page, "As the system");
  expect(await background(page)).toBe(LIGHT);
  expect(await barColors(page)).toEqual(["#f5f5f5", "#1a1a1a"]);
});

/** A computed rgb() color as #rrggbb, as theme-color and the manifest write it. */
function hex(rgb: string): string {
  return "#" + rgb.match(/\d+/g)!.slice(0, 3).map((n) => Number(n).toString(16).padStart(2, "0")).join("");
}

// iOS tints the status bar with theme-color and fades it into the page, so a
// bar color other than the page's shows as a grey band over the search box.
test("the browser's bar has the page's own color, light and dark, so no band shows where they meet", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 760 });
  for (const scheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme: scheme });
    await openApp(page);
    const [light, dark] = await barColors(page);
    expect(scheme === "light" ? light : dark).toBe(hex(await background(page)));
  }
  const manifest = await (await page.request.get("/manifest.json")).json();
  await page.emulateMedia({ colorScheme: "light" });
  await openApp(page);
  expect(manifest.theme_color).toBe(hex(await background(page)));
  expect(manifest.background_color).toBe(hex(await background(page)));
});
