/**
 * The tag tree (notes-spec §4.2, §9): tags with their counts in the sidebar,
 * each tag's notes at its own address, searching inside a tag, renaming and
 * moving tags, and the phone's Tags view.
 */

import { expect, test } from "./fixtures";
import { card, editor, moveToTrash, newNote, openApp, openDetails, pushed, typeAtEnd } from "./helpers";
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

test("a tag in a note's details opens that tag, and a note started in a tag is offered it", async ({ page }) => {
  await openApp(page);
  await newNote(page, "Garden hose\n#house/garden");
  await openDetails(page);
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
  await openDetails(page);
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

const renameField = (page: Page) => page.getByLabel(/^New name/);

test("renaming a tag rewrites it in every note, the open one and those in Trash too, on every device", async ({ page, newDevice }) => {
  await openApp(page);
  await newNote(page, "Old plan\n#House/Garden");
  await moveToTrash(page);
  await newNote(page, "Garden hose\n#house/garden");
  await newNote(page, "Garden beds\n#house/garden/beds");
  await newNote(page, "Roof\n#house/roof");
  await newNote(page, "Mulch\n#garden");
  await toggle(page, "house").click();
  await tag(page, "garden").last().click();
  await expect.poll(() => address(page)).toBe("/tags/house/garden");
  await card(page, "Garden hose").click();

  // Escape leaves the tag as it was.
  await page.getByRole("button", { name: "Rename #house/garden" }).click();
  await expect(renameField(page)).toBeFocused();
  await expect(renameField(page)).toHaveValue("house/garden");
  await page.keyboard.press("Escape");
  await expect(page.getByRole("button", { name: "Rename #house/garden" })).toBeFocused();

  await page.getByRole("button", { name: "Rename #house/garden" }).click();
  await renameField(page).fill("Garden");
  await expect(page.locator(".rename-preview")).toHaveText("Changes 3 notes, 1 of them in Trash. #garden exists already: these notes join it.");
  await page.getByRole("button", { name: "Rename", exact: true }).click();
  await expect(page.locator(".list-head h2")).toHaveText("#garden");
  await expect(page.locator(".note-card .card-title")).toHaveText(["Mulch", "Garden beds", "Garden hose"]);
  await expect.poll(() => rows(page)).toEqual(["#garden 3", "#house 1", "#roof 1"]);
  await expect(editor(page).locator(".cm-line")).toHaveText(["Garden hose", "#garden"]);

  // The open note goes on from the renamed text.
  await typeAtEnd(page, " #hose");
  await pushed(page);
  const other = await newDevice();
  await openApp(other);
  await card(other, "Garden hose").click();
  await expect(editor(other).locator(".cm-line")).toHaveText(["Garden hose", "#garden #hose"]);
  await other.getByRole("navigation", { name: "Notes" }).getByRole("button", { name: /^Trash/ }).click();
  await card(other, "Old plan").click();
  await expect(editor(other).locator(".cm-line")).toHaveText(["Old plan", "#garden"]);
});

test("a tag moves under another, and a name that is not a tag is refused", async ({ page }) => {
  await openApp(page);
  await newNote(page, "Roof\n#house/roof");
  await tag(page, "house").click();
  await page.getByRole("button", { name: "Rename #house" }).click();
  await renameField(page).fill("2 places");
  await expect(page.locator(".rename-preview")).toHaveText("");
  await page.getByRole("button", { name: "Rename", exact: true }).click();
  await expect.poll(() => renameField(page).evaluate((el) => (el as HTMLInputElement).validity.valid)).toBe(false);
  await expect.poll(() => address(page)).toBe("/tags/house");

  await renameField(page).fill("places/house");
  await expect(page.locator(".rename-preview")).toHaveText("Changes 1 note.");
  await page.keyboard.press("Enter");
  await expect.poll(() => address(page)).toBe("/tags/places/house");
  await expect.poll(() => rows(page)).toEqual(["#places 1", "#house 1"]);
});

const LONG = "projects/infrastructure-modernisation-programme/kubernetes-cluster-migration-and-observability";

/** How far the page or the open note's details are wider than it may be, in pixels. */
const overflow = (page: Page) =>
  page.evaluate(() => {
    const details = document.querySelector(".details-panel");
    return Math.max(document.documentElement.scrollWidth - innerWidth, details ? details.scrollWidth - details.clientWidth : 0);
  });

test("a long tag is cut short with its whole name on hover, and its view leads up to the tags above it", async ({ page }) => {
  await openApp(page);
  await newNote(page, `Cluster notes\nSome text. #${LONG} #ops`);
  await page.goto(`/tags/${LONG}`);
  await expect(page.locator(".list-head h2")).toHaveText("#kubernetes-cluster-migration-and-observability");
  await card(page, "Cluster notes").click();
  await openDetails(page);
  await expect(page.getByRole("button", { name: `#${LONG}`, exact: true })).toHaveAttribute("title", `#${LONG}`);
  expect(await overflow(page)).toBe(0);

  await page.getByRole("navigation", { name: "Tags above" }).getByRole("button", { name: "#infrastructure-modernisation-programme" }).click();
  await expect(page.locator(".list-head h2")).toHaveText("#infrastructure-modernisation-programme");
  await expect(page.getByRole("navigation", { name: "Tags above" }).getByRole("button")).toHaveText(["#projects"]);

  await page.setViewportSize({ width: 375, height: 812 });
  await page.goto(`/tags/${LONG}`);
  await expect(page.locator(".list-head h2")).toBeVisible();
  expect(await overflow(page)).toBe(0);
});
