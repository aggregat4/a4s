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
  expect(await barColors(page)).toEqual(["#dedede", "#dedede"]);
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
  expect(await barColors(page)).toEqual(["#dedede", "#262626"]);
});
