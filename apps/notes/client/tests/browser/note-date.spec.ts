/**
 * Note date correction (notes-spec §4.4, §9): a note is listed under the day
 * set in its details, on every device, until it is set back to its creation
 * day.
 */

import { expect, test } from "./fixtures";
import { card, newNote, openApp, openDetails, pushed } from "./helpers";
import type { Page } from "@playwright/test";

const titles = (page: Page) => page.locator(".note-card .card-title");
const dateField = (page: Page) => page.getByLabel("Note date");

test("a note's date lists it under another day, on every device, until it is set back", async ({ page, newDevice }) => {
  await openApp(page);
  await newNote(page, "Trip journal");
  await newNote(page, "Errand");
  await card(page, "Trip journal").click();
  const meta = page.locator(".note-meta");

  // Escape leaves the date as it was, and the details open.
  await openDetails(page);
  await page.getByRole("button", { name: "Change date" }).click();
  await expect(dateField(page)).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("button", { name: "Change date" })).toBeFocused();

  await page.getByRole("button", { name: "Change date" }).click();
  await dateField(page).fill("2020-01-15");
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByRole("button", { name: "Change date" })).toBeFocused();
  await expect(meta).toContainText("15 Jan 2020 (corrected)");
  await expect(page.locator(".note-day:visible")).toHaveText("15 Jan 2020");
  await expect(titles(page)).toHaveText(["Errand", "Trip journal"]);
  await expect(page.getByRole("region", { name: "January 2020" })).toContainText("Trip journal");
  await page.getByRole("searchbox").fill("before:2021");
  await expect(titles(page)).toHaveText(["Trip journal"]);
  await page.getByRole("searchbox").fill("");
  await pushed(page);

  const other = await newDevice();
  await openApp(other);
  await expect(other.getByRole("region", { name: "January 2020" })).toContainText("Trip journal");

  await openDetails(page);
  await page.getByRole("button", { name: "Change date" }).click();
  await page.getByRole("button", { name: "Use created date" }).click();
  await expect(meta).not.toContainText("corrected");
  await expect(page.getByRole("region", { name: "January 2020" })).toHaveCount(0);
  await expect(titles(page)).toHaveText(["Errand", "Trip journal"]);
});
