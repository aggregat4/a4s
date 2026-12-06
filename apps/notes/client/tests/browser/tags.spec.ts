/**
 * The tag tree (notes-spec §4.2, §9): tags with their counts in the sidebar,
 * each tag's notes at its own address, searching inside a tag, and the
 * phone's Tags view.
 */

import { expect, test } from "./fixtures";
import { card, editor, newNote, openApp } from "./helpers";
import type { Page } from "@playwright/test";

const sidebar = (page: Page) => page.getByRole("navigation", { name: "Notes" });
const tree = (page: Page) => sidebar(page).getByRole("region", { name: "Tags" });
const tag = (page: Page, name: string) => tree(page).getByRole("button", { name: new RegExp(`^#${name} \\d+$`) });
const toggle = (page: Page, path: string) => tree(page).getByRole("button", { name: `Tags under #${path}` });
const searchField = (page: Page) => page.getByRole("searchbox");
const address = (page: Page) => new URL(page.url()).pathname + new URL(page.url()).search;

/** The visible rows of the tag tree, as "#name count". */
async function rows(page: Page): Promise<string[]> {
  return (await tree(page).locator(".tag-item").allInnerTexts()).map((t) => t.replace(/\s+/g, " ").trim());
}

test("the tag tree counts notes, opens a tag's notes at its address, and searches inside it", async ({ page }) => {
  await openApp(page);
  await newNote(page, "Garden hose\n#house/garden");
  await newNote(page, "Roof tiles\n#house/roof");
  await newNote(page, "Garden roses\n#house/garden #flowers");
  await newNote(page, "Servers\n#sysadmin");

  await expect.poll(() => rows(page)).toEqual(["#flowers 1", "#house 3", "#sysadmin 1"]);
  await toggle(page, "house").click();
  await expect.poll(() => rows(page)).toEqual(["#flowers 1", "#house 3", "#garden 2", "#roof 1", "#sysadmin 1"]);

  await tag(page, "garden").click();
  await expect.poll(() => address(page)).toBe("/tags/house/garden");
  await expect(page).toHaveTitle("#house/garden – A4 Notes");
  await expect(page.locator(".note-card .card-title")).toHaveText(["Garden roses", "Garden hose"]);

  // Searching stays inside the tag, shown as a chip that searches all notes when removed.
  await searchField(page).fill("roses");
  await expect.poll(() => address(page)).toBe("/tags/house/garden?q=roses");
  await expect(page.locator(".note-card .card-title")).toHaveText(["Garden roses"]);
  await searchField(page).fill("tiles");
  await expect(page.getByText("No notes in #house/garden match.")).toBeVisible();
  await page.getByRole("button", { name: "Search all notes", exact: true }).click();
  await expect.poll(() => address(page)).toBe("/?q=tiles");
  await expect(page.locator(".note-card .card-title")).toHaveText(["Roof tiles"]);
  await page.goBack();
  await expect.poll(() => address(page)).toBe("/tags/house/garden?q=tiles");
  await page.getByRole("button", { name: "Search all notes, not only #house/garden" }).click();
  await expect.poll(() => address(page)).toBe("/?q=tiles");

  // A bookmark of a tag opens it, with the tree open down to it.
  await page.goto("/tags/house/roof");
  await expect(tag(page, "roof")).toHaveAttribute("aria-current", "page");
  await expect(page.locator(".note-card .card-title")).toHaveText(["Roof tiles"]);
});

test("a tag in a note's footer opens that tag, and a note started in a tag is offered it", async ({ page }) => {
  await openApp(page);
  await newNote(page, "Garden hose\n#house/garden");
  await page.getByRole("list", { name: "Tags" }).getByRole("button", { name: "#house/garden" }).click();
  await expect.poll(() => address(page)).toBe("/tags/house/garden");

  await page.getByRole("button", { name: "New note" }).click();
  await page.keyboard.type("Seed list");
  await page.getByRole("button", { name: "Add tag house/garden" }).click();
  await expect(editor(page)).toHaveText(/^Seed list#house\/garden$/);
  await expect(page.getByRole("button", { name: "Add tag house/garden" })).toHaveCount(0);
  await expect(page.locator(".note-card .card-title")).toHaveText(["Seed list", "Garden hose"]);
});

test("a tag no note carries any more leaves the tree", async ({ page }) => {
  await openApp(page);
  await newNote(page, "Errand\n#errands");
  await expect.poll(() => rows(page)).toEqual(["#errands 1"]);
  await page.getByRole("list", { name: "Tags" }).getByRole("button", { name: "Remove tag errands" }).click();
  await expect(tree(page)).toHaveCount(0);
  await expect(card(page, "Errand")).toBeVisible();
});

test("on a phone, Tags shows the tag tree and Settings on their own", async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 812 });
  await openApp(page);
  await newNote(page, "Garden hose\n#house/garden");
  await page.getByRole("button", { name: "← Notes" }).click();

  const bar = page.getByRole("navigation", { name: "Sections" });
  await bar.getByRole("button", { name: "Tags" }).click();
  await expect(tree(page)).toBeVisible();
  await expect(sidebar(page).getByRole("button", { name: "Settings" })).toBeVisible();
  await expect(page.locator(".list-pane")).toBeHidden();

  await tag(page, "house").click();
  await expect.poll(() => address(page)).toBe("/tags/house");
  await expect(tree(page)).toBeHidden();
  await expect(card(page, "Garden hose")).toBeVisible();
  await expect(bar.getByRole("button", { name: "Tags" })).toHaveAttribute("aria-current", "page");
});
