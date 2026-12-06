/**
 * Inbox triage (notes-spec §9): the Inbox opens at its oldest note with
 * controls to tag it, file it, skip it or move it to Trash, and suggested
 * tags from similar notes; each action goes on to the next note.
 */

import { expect, test } from "./fixtures";
import { editor, newNote, openApp } from "./helpers";
import type { Page } from "@playwright/test";

const collection = (page: Page, name: string) => page.getByRole("navigation", { name: "Notes" }).getByRole("button", { name: new RegExp(`^${name}\\s*\\d+$`) });
const count = (page: Page, name: string) => collection(page, name).locator(".count");
const triage = (page: Page) => page.getByRole("region", { name: "Sort the Inbox" });
const address = (page: Page) => new URL(page.url()).pathname;

async function notes(page: Page): Promise<void> {
  await openApp(page);
  await newNote(page, "Hetzner reboot\nReboot the server after the kernel update.\n#sysadmin");
  await newNote(page, "Kernel update\nThe server needs a reboot.");
  await newNote(page, "Groceries\nMilk and bread.");
  await newNote(page, "Weather\nRain all week.");
  await newNote(page, "Draft\nNothing yet.");
}

test("the Inbox is sorted oldest first: tag, skip, file, trash, each going on to the next note", async ({ page }) => {
  await notes(page);
  await collection(page, "Inbox").click();
  await expect(count(page, "Inbox")).toHaveText("4");
  await expect(editor(page)).toContainText("Kernel update");
  await expect(triage(page)).toBeVisible();

  // A suggested tag, from the similar note, with its key.
  await expect(triage(page).getByRole("button", { name: "Tag sysadmin" })).toContainText("1");
  await page.keyboard.press("1");
  await expect(editor(page)).toContainText("Groceries");
  await expect(count(page, "Inbox")).toHaveText("3");

  await page.keyboard.press("s");
  await expect(editor(page)).toContainText("Weather");
  await page.keyboard.press("f");
  await expect(editor(page)).toContainText("Draft");
  await expect(count(page, "Inbox")).toHaveText("2");
  // Moving to Trash from triage does not ask: a note in Trash can be restored.
  await page.keyboard.press("d");
  await expect(editor(page)).toContainText("Groceries");
  await expect(count(page, "Trash")).toHaveText("1");

  await page.keyboard.press("t");
  await expect(triage(page).getByRole("combobox", { name: "Tag this note" })).toBeFocused();
  await page.keyboard.type("shopping");
  await page.keyboard.press("Enter");
  await expect(count(page, "Inbox")).toHaveText("0");
  await expect(triage(page)).toHaveCount(0);

  await page.getByRole("searchbox").fill("is:filed");
  await expect(page.locator(".note-card .card-title")).toHaveText(["Weather"]);
  await page.getByRole("searchbox").fill("#shopping");
  await expect(page.locator(".note-card .card-title")).toHaveText(["Groceries"]);
  await page.getByRole("searchbox").fill("#sysadmin");
  await expect(page.locator(".note-card .card-title")).toHaveText(["Kernel update", "Hetzner reboot"]);
});

test("the triage controls work with the mouse, and leave a note tagged by typing in place", async ({ page }) => {
  await notes(page);
  await collection(page, "Inbox").click();
  await triage(page).getByRole("button", { name: "Skip" }).click();
  await expect(editor(page)).toContainText("Groceries");
  await triage(page).getByRole("button", { name: "File without tag" }).click();
  await expect(editor(page)).toContainText("Weather");

  // A tag typed in the text takes the note out of the Inbox without moving on.
  await editor(page).click();
  await page.keyboard.press("Control+End");
  await page.keyboard.type(" #weather");
  await expect(triage(page)).toHaveCount(0);
  await expect(editor(page)).toContainText("Weather");
});

test("on a phone, the Inbox opens at its oldest note, with the whole Inbox one step back", async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 812 });
  await notes(page);
  await page.getByRole("button", { name: "← Notes" }).click();
  await page.getByRole("navigation", { name: "Sections" }).getByRole("button", { name: /^Inbox/ }).click();
  await expect(editor(page)).toContainText("Kernel update");
  await expect(triage(page)).toBeVisible();
  await expect.poll(() => address(page)).toMatch(/^\/notes\//);
  await page.getByRole("button", { name: "← Notes" }).click();
  await expect.poll(() => address(page)).toBe("/inbox");
  await expect(page.locator(".note-card .card-title")).toHaveText(["Kernel update", "Groceries", "Weather", "Draft"]);
});

test("a tag added to a note that ends inside a code block closes the block first", async ({ page }) => {
  await openApp(page);
  await newNote(page, "Whisper\nThen translate:\n```\nwhisper.cpp -m large.bin");
  await collection(page, "Inbox").click();
  await expect(count(page, "Inbox")).toHaveText("1");
  await page.keyboard.press("t");
  await page.keyboard.type("sysadmin");
  await page.keyboard.press("Enter");
  await expect(count(page, "Inbox")).toHaveText("0");
  await page.getByRole("searchbox").fill("#sysadmin");
  await expect(page.locator(".note-card .card-title")).toHaveText(["Whisper"]);
});
