import { expect, test } from "@playwright/test";
import { capture, card, editor, openApp, storedDraft, typeAtEnd } from "./helpers";

test("a captured note without tags goes to the Inbox, one with tags does not", async ({ page }) => {
  await openApp(page);
  await page.keyboard.press("n");
  const sheet = page.getByRole("dialog", { name: "New note" });
  const field = sheet.getByRole("textbox", { name: "Note text" });
  await expect(field).toBeFocused();
  await expect(sheet).toContainText("goes to the Inbox");
  await field.fill("Call the plumber");
  await field.press("Control+Enter");
  await capture(page, "Garden plans\nTomatoes by the wall #house/garden");

  await expect(page.getByRole("button", { name: /Inbox\s*1/ }).first()).toBeVisible();
  await page.getByRole("button", { name: /^Inbox/ }).first().click();
  await expect(card(page, "Call the plumber")).toBeVisible();
  await expect(card(page, "Garden plans")).toHaveCount(0);
});

test("the capture stamp shows the tags found so far", async ({ page }) => {
  await openApp(page);
  await page.getByRole("button", { name: "New note" }).first().click();
  const sheet = page.getByRole("dialog", { name: "New note" });
  await sheet.getByRole("textbox").fill("Idea #Work/Planning and `#code`");
  await expect(sheet).toContainText("#work/planning");
  await expect(sheet).not.toContainText("#code ");
});

test("a capture draft survives closing the sheet and reloading", async ({ page }) => {
  await openApp(page);
  await page.getByRole("button", { name: "New note" }).first().click();
  await page.getByRole("dialog").getByRole("textbox").fill("Half a thought");
  await page.keyboard.press("Escape");
  // The app shows no status for drafts; wait until it is stored, as a
  // restart a moment later would find it.
  await expect.poll(() => storedDraft(page)).toBe("Half a thought");
  await page.reload();
  await expect(page.getByRole("searchbox", { name: "Search notes" })).toBeVisible();

  await page.getByRole("button", { name: "New note" }).first().click();
  const field = page.getByRole("dialog").getByRole("textbox");
  await expect(field).toHaveValue("Half a thought");
  await field.press("End");
  await field.pressSequentially(", finished");
  await field.press("Control+Enter");
  await expect(card(page, "Half a thought, finished")).toBeVisible();

  // Saving the note removed the draft.
  await page.reload();
  await page.getByRole("button", { name: "New note" }).first().click();
  await expect(page.getByRole("dialog").getByRole("textbox")).toHaveValue("");
});

test("search finds words as they are typed, with or without accents", async ({ page }) => {
  await openApp(page);
  await capture(page, "Größe der Hetzner Server\nDisk sizes");
  await capture(page, "Muesli recipe\nOats and nuts");
  await capture(page, "Server rack\nNotes on the rack");

  const search = page.getByRole("searchbox", { name: "Search notes" });
  await search.fill("grosse");
  await expect(page.locator(".note-card")).toHaveCount(1);
  await expect(card(page, "Größe der Hetzner Server").locator("mark")).toHaveText("Größe");

  await search.fill("hetz serv");
  await expect(page.locator(".note-card")).toHaveCount(1);

  await search.fill("serv");
  await expect(page.locator(".note-card")).toHaveCount(2);

  await search.fill("nothing-like-this");
  await expect(page.getByText("No notes match.")).toBeVisible();

  // Enter opens the first result and puts the cursor in it.
  await search.fill("oats");
  await search.press("Enter");
  await expect(editor(page)).toBeFocused();
  await expect(editor(page).locator(".cm-search-match")).toHaveText("Oats");

  await search.focus();
  await search.press("Escape");
  await expect(search).toHaveValue("");
  await expect(page.locator(".note-card")).toHaveCount(3);
});

test("the list groups notes by the month and day they were captured", async ({ page }) => {
  await page.clock.setFixedTime(new Date("2026-10-30T09:00:00+01:00"));
  await openApp(page);
  await capture(page, "October note");
  await page.clock.setFixedTime(new Date("2026-11-03T23:30:00+01:00"));
  await capture(page, "Late on the third");
  await page.clock.setFixedTime(new Date("2026-11-04T08:15:00+01:00"));
  await capture(page, "Morning of the fourth");

  const headings = page.locator(".month-head, .day-head");
  await expect(headings).toHaveText([
    "November 2026",
    /^Wednesday,? 4 November 2026$/,
    /^Tuesday,? 3 November 2026$/,
    "October 2026",
    /^Friday,? 30 October 2026$/,
  ]);
  await expect(card(page, "Late on the third").locator("time")).toHaveText("23:30");

  await page.getByRole("combobox", { name: "Order" }).selectOption("oldest");
  await expect(page.locator(".card-title")).toHaveText(["October note", "Late on the third", "Morning of the fourth"]);
});

test("j and k move through the list", async ({ page }) => {
  await page.clock.setFixedTime(new Date("2026-11-01T10:00:00+01:00"));
  await openApp(page);
  await capture(page, "First");
  await page.clock.setFixedTime(new Date("2026-11-02T10:00:00+01:00"));
  await capture(page, "Second");
  await page.locator("body").click({ position: { x: 1, y: 1 } });
  await page.keyboard.press("Escape");

  await page.keyboard.press("j");
  await expect(card(page, "First")).toHaveAttribute("aria-current", "true");
  await page.keyboard.press("k");
  await expect(card(page, "Second")).toHaveAttribute("aria-current", "true");
});

test("inline tags are found in the text and can be added and removed", async ({ page }) => {
  await openApp(page);
  await capture(page, "Shopping\nMilk and eggs");
  await card(page, "Shopping").click();

  await typeAtEnd(page, " #errands");
  const tags = page.getByRole("list", { name: "Tags" });
  await expect(tags.locator(".tag-link")).toHaveText(["#errands"]);

  // Adding a tag adds it to the text.
  await tags.getByRole("textbox", { name: "Add tag" }).fill("Home");
  await tags.getByRole("textbox", { name: "Add tag" }).press("Enter");
  await expect(editor(page)).toContainText("#home");
  await expect(tags.locator(".tag-link")).toHaveText(["#errands", "#home"]);

  // Removing one removes it from the text.
  await tags.getByRole("button", { name: "Remove tag errands" }).click();
  await expect(editor(page)).not.toContainText("#errands");
  await expect(tags.locator(".tag-link")).toHaveText(["#home"]);

  // A tag searches for its notes.
  await tags.getByRole("button", { name: "#home" }).click();
  await expect(page.getByRole("searchbox", { name: "Search notes" })).toHaveValue("#home");
  await expect(page.locator(".note-card")).toHaveCount(1);

  // Undo is per note and covers tag changes.
  await editor(page).click();
  await page.keyboard.press("Control+z");
  await expect(editor(page)).toContainText("#errands");
});

test("Enter continues a list and ends it on an empty item", async ({ page }) => {
  await openApp(page);
  await capture(page, "List");
  await card(page, "List").click();
  await editor(page).click();
  await page.keyboard.press("Control+End");
  await page.keyboard.type("\n- one");
  await page.keyboard.press("Enter");
  await page.keyboard.type("two");
  await page.keyboard.press("Enter");
  await page.keyboard.press("Enter");
  await page.keyboard.type("after");
  // Enter on the empty item removed its marker and ended the list.
  await expect(editor(page).locator(".cm-line")).toHaveText(["List", "- one", "- two", "after"]);
});

test("the cursor in a link shows a control to open it", async ({ page }) => {
  await openApp(page);
  await capture(page, "Links\nSee https://example.org/page for more");
  await card(page, "Links").click();
  await expect(page.getByRole("link", { name: "Open link" })).toHaveCount(0);
  await editor(page).getByText("https://example.org/page").click();
  await expect(page.getByRole("link", { name: "Open link" })).toHaveAttribute("href", "https://example.org/page");
});
