import { expect, test } from "./fixtures";
import { card, editor, newNote, openApp } from "./helpers";
import type { Page } from "@playwright/test";

// Every view has an address (notes-spec §9): bookmarks, reloading, Back and
// Forward.

/** The path and query of the page's address. */
function address(page: Page): string {
  const url = new URL(page.url());
  return url.pathname + url.search;
}

const collection = (page: Page, name: string) => page.getByRole("navigation", { name: "Notes" }).getByRole("button", { name: new RegExp(`^${name}`) });
const searchField = (page: Page) => page.getByRole("searchbox", { name: "Search notes" });

test("each view has an address that a reload returns to", async ({ page }) => {
  await openApp(page);
  await newNote(page, "Garden plans\nRoses #house");
  await newNote(page, "Call the plumber");

  await collection(page, "Inbox").click();
  await expect.poll(() => address(page)).toBe("/inbox");
  await expect(page).toHaveTitle("Inbox – A4 Notes");
  await page.reload();
  await expect(collection(page, "Inbox")).toHaveAttribute("aria-current", "page");
  await expect(card(page, "Call the plumber")).toBeVisible();
  await expect(card(page, "Garden plans")).toHaveCount(0);

  await searchField(page).fill("garden");
  await expect.poll(() => address(page)).toBe("/?q=garden");
  await page.reload();
  await expect(searchField(page)).toHaveValue("garden");
  await expect(card(page, "Garden plans")).toBeVisible();
  await expect(card(page, "Call the plumber")).toHaveCount(0);

  await card(page, "Garden plans").click();
  await expect.poll(() => address(page)).toMatch(/^\/notes\/[0-9A-Z]{26}\?q=garden$/);
  await expect(page).toHaveTitle("Garden plans – A4 Notes");
  await page.reload();
  await expect(editor(page)).toContainText("Garden plans");
  await expect(searchField(page)).toHaveValue("garden");
});

test("Back and Forward move between views, and a search is one step", async ({ page }) => {
  await openApp(page);
  await newNote(page, "Garden plans #house");
  const noteAddress = address(page);
  expect(noteAddress).toMatch(/^\/notes\//);

  await collection(page, "Inbox").click();
  await expect.poll(() => address(page)).toBe("/inbox");
  // Typed one key at a time, as a person does.
  await searchField(page).click();
  await page.keyboard.type("gard");
  await expect.poll(() => address(page)).toBe("/?q=gard");
  await card(page, "Garden plans").click();
  await expect.poll(() => address(page)).toBe(`${noteAddress}?q=gard`);

  await page.goBack();
  await expect.poll(() => address(page)).toBe("/?q=gard");
  await expect(searchField(page)).toHaveValue("gard");
  await page.goBack();
  await expect.poll(() => address(page)).toBe("/inbox");
  await expect(searchField(page)).toHaveValue("");
  await expect(collection(page, "Inbox")).toHaveAttribute("aria-current", "page");
  await page.goBack();
  await expect.poll(() => address(page)).toBe(noteAddress);
  await expect(editor(page)).toContainText("Garden plans");

  await page.goForward();
  await page.goForward();
  await expect.poll(() => address(page)).toBe("/?q=gard");
  await expect(searchField(page)).toHaveValue("gard");
});

test("on a phone, the way back from a note is a step back in history", async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 812 });
  await openApp(page);
  await page.getByRole("button", { name: "New note" }).click();
  // The editor has the focus at once, so a phone's keyboard opens.
  await expect(editor(page)).toBeFocused();
  await page.keyboard.type("Shopping list");
  await expect(page.getByRole("status").filter({ hasText: /^Saved$/ })).toBeVisible();
  await page.getByRole("button", { name: "← Notes" }).click();
  await expect.poll(() => address(page)).toBe("/");
  await expect(card(page, "Shopping list")).toBeVisible();
  await page.goForward();
  await expect(editor(page)).toContainText("Shopping list");
});

test("a bookmark opens on a device that has not loaded the app yet", async ({ page }) => {
  await page.goto("/inbox?q=plumber");
  await expect(searchField(page)).toHaveValue("plumber");
  // Searching from the Inbox covers all notes (notes-spec §6).
  await expect.poll(() => address(page)).toBe("/?q=plumber");
  await expect(page.getByText("No notes match.")).toBeVisible();

  // A note this device does not have: a message, and no editor to type into.
  await page.goto("/notes/01JDE2Q7K0000000000000000A");
  await expect(page.getByText("This note is not on this device.")).toBeVisible();
  await expect(editor(page)).toHaveCount(0);
  await expect(page).toHaveTitle("A4 Notes");
});

test("other paths are not pages of the app", async ({ request }) => {
  for (const path of ["/nothing", "/notes", "/notes/a/b", "/inbox/x"]) {
    expect((await request.get(path)).status(), path).toBe(404);
  }
});
