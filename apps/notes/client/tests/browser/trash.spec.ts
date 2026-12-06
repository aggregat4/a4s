/**
 * Trash (notes-spec §4.4, §9): Move to Trash asks first, a note in Trash is
 * listed only there and can be restored, and both reach other devices.
 */

import { expect, test } from "./fixtures";
import { card, newNote, openApp, pushed } from "./helpers";
import type { Page } from "@playwright/test";

const collection = (page: Page, name: string) => page.getByRole("navigation", { name: "Notes" }).getByRole("button", { name: new RegExp(`^${name}\\s*\\d+$`) });
const count = (page: Page, name: string) => collection(page, name).locator(".count");
const address = (page: Page) => new URL(page.url()).pathname + new URL(page.url()).search;
const titles = (page: Page) => page.locator(".note-card .card-title");

test("a note moved to Trash leaves every other list, is found in Trash, and can be restored", async ({ page }) => {
  await openApp(page);
  await newNote(page, "Old hose\n#house/garden");
  await newNote(page, "Unsorted thought");
  await expect(count(page, "Inbox")).toHaveText("1");

  // Moving to Trash asks first, in place.
  await page.getByRole("button", { name: "Move to Trash…" }).click();
  await expect(page.getByText("Move this note to Trash?")).toBeVisible();
  await page.getByRole("button", { name: "Cancel" }).click();
  await expect(page.getByText("Move this note to Trash?")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Move to Trash…" })).toBeFocused();
  await page.getByRole("button", { name: "Move to Trash…" }).click();
  await page.getByRole("button", { name: "Move to Trash", exact: true }).click();

  // The note stays open, saying where it is.
  await expect(page.getByText("This note is in Trash.")).toBeVisible();
  await expect(page.getByRole("button", { name: "Move to Trash…" })).toHaveCount(0);
  await expect(count(page, "Inbox")).toHaveText("0");
  await expect(count(page, "All notes")).toHaveText("1");
  await expect(count(page, "Trash")).toHaveText("1");

  await collection(page, "All notes").click();
  await expect(titles(page)).toHaveText(["Old hose"]);

  await collection(page, "Trash").click();
  await expect.poll(() => address(page)).toBe("/trash");
  await expect(page).toHaveTitle("Trash – A4 Notes");
  await expect(titles(page)).toHaveText(["Unsorted thought"]);
  // A search in Trash stays in Trash.
  await page.getByRole("searchbox").fill("hose");
  await expect(page.getByText("No notes in Trash match.")).toBeVisible();
  await page.getByRole("searchbox").fill("unsorted");
  await expect.poll(() => address(page)).toBe("/trash?q=unsorted");
  await page.reload();
  await expect(titles(page)).toHaveText(["Unsorted thought"]);

  await card(page, "Unsorted thought").click();
  await page.getByRole("button", { name: "Restore" }).click();
  await expect(page.getByText("This note is in Trash.")).toHaveCount(0);
  await expect(count(page, "Trash")).toHaveText("0");
  await expect(count(page, "Inbox")).toHaveText("1");
  await page.getByRole("searchbox").fill("");
  await expect(page.getByText("Trash is empty.")).toBeVisible();
});

test("a tag whose notes are all in Trash leaves the tag tree", async ({ page }) => {
  await openApp(page);
  await newNote(page, "Errand\n#errands");
  const tree = page.getByRole("region", { name: "Tags" });
  await expect(tree).toBeVisible();
  await page.getByRole("button", { name: "Move to Trash…" }).click();
  await page.getByRole("button", { name: "Move to Trash", exact: true }).click();
  await expect(tree).toHaveCount(0);
});

test("moving to Trash and restoring reach another device", async ({ page, newDevice }) => {
  await openApp(page);
  await newNote(page, "Shared errand");
  await page.getByRole("button", { name: "Move to Trash…" }).click();
  await page.getByRole("button", { name: "Move to Trash", exact: true }).click();
  await expect(page.getByText("This note is in Trash.")).toBeVisible();
  await pushed(page);

  const other = await newDevice();
  await openApp(other);
  await expect(count(other, "Trash")).toHaveText("1");
  await expect(card(other, "Shared errand")).toHaveCount(0);
  await collection(other, "Trash").click();
  await card(other, "Shared errand").click();
  await other.getByRole("button", { name: "Restore" }).click();
  await pushed(other);

  await page.reload();
  await expect(count(page, "Trash")).toHaveText("0");
  await expect(card(page, "Shared errand")).toBeVisible();
});
