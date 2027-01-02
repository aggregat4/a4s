/**
 * The open note's controls and details (notes-spec §9): only its date and
 * three buttons are beside the text. Details opens its tags, metadata and
 * Move to Trash, which always show where there is room beside the note.
 */

import { expect, test, type Page } from "./fixtures";
import { details, editor, moveToTrash, newNote, openApp, openDetails } from "./helpers";

const PHONE = { width: 390, height: 760 };
const button = (page: Page) => page.getByRole("button", { name: "Details" });
const firstLine = async (page: Page) => (await page.locator(".cm-line").first().boundingBox())!;

test("on a phone, a note shows its date above the text, and the rest behind Details", async ({ page }) => {
  await page.clock.setFixedTime(new Date("2026-11-25T09:14:00+01:00"));
  await page.setViewportSize(PHONE);
  await openApp(page);
  await newNote(page, "Wifi at the cabin\n#places/cabin");
  const day = page.locator(".note-day:visible");
  await expect(day).toHaveText(/^25 Nov 2026$/);
  const [date, line] = [(await day.boundingBox())!, await firstLine(page)];
  expect(date.y + date.height).toBeLessThanOrEqual(line.y);
  await expect(details(page)).toBeHidden();
  await expect(button(page)).toHaveAttribute("aria-expanded", "false");

  // Opening covers the text and does not move it.
  await openDetails(page);
  await expect(button(page)).toHaveAttribute("aria-expanded", "true");
  await expect(details(page)).toContainText("Europe/Brussels");
  await expect(details(page).getByRole("button", { name: "Move to Trash…" })).toBeVisible();
  expect((await firstLine(page)).y).toBe(line.y);
});

for (const width of [320, 360, 390, 820, 1101, 1280, 1830, 1920]) {
  test(`at ${width}px, the note's controls fit, with its details open too`, async ({ page }) => {
    await page.setViewportSize({ width, height: 760 });
    await openApp(page);
    await newNote(page, "Fits #house/garden/vegetables/tomatoes/heirloom-varieties");
    if (await button(page).isVisible()) await openDetails(page);
    const tooWide = await page.evaluate(() =>
      [".note-section", ".note-head", ".details-panel"].filter((s) => {
        const el = document.querySelector(s)!;
        return el.scrollWidth > el.clientWidth;
      }),
    );
    expect(tooWide).toEqual([]);
    const panel = (await page.locator(".details-panel").boundingBox())!;
    const column = (await page.locator(".note-section").boundingBox())!;
    expect(panel.x).toBeGreaterThanOrEqual(column.x);
    expect(panel.x + panel.width).toBeLessThanOrEqual(column.x + column.width);
  });
}

test("Details closes at Escape, at a second press, and when the user goes on in the text", async ({ page }) => {
  await openApp(page);
  await newNote(page, "Closing");
  await openDetails(page);
  await page.getByRole("textbox", { name: "Add tag" }).focus();
  await page.keyboard.press("Escape");
  await expect(details(page)).toBeHidden();
  await expect(button(page)).toBeFocused();

  await openDetails(page);
  await button(page).click();
  await expect(details(page)).toBeHidden();

  await openDetails(page);
  await editor(page).click({ position: { x: 5, y: 5 } });
  await expect(details(page)).toBeHidden();
  await expect(editor(page)).toBeFocused();
});

test("after Move to Trash, Details closes, so the note says where it is", async ({ page }) => {
  await page.setViewportSize(PHONE);
  await openApp(page);
  await newNote(page, "Old receipts");
  await moveToTrash(page);
  await expect(details(page)).toBeHidden();
  await expect(page.getByRole("button", { name: "Restore" })).toBeVisible();
});

test("where there is room beside the note, its details always show there and stay while it scrolls", async ({ page }) => {
  await page.setViewportSize({ width: 1920, height: 700 });
  await openApp(page);
  await newNote(page, `Long note\n${Array.from({ length: 60 }, (_, i) => `Line ${i + 1}`).join("\n")}`);
  await expect(details(page)).toBeVisible();
  await expect(button(page)).toBeHidden();
  const panel = (await page.locator(".details-panel").boundingBox())!;
  const text = (await editor(page).boundingBox())!;
  expect(panel.x).toBeGreaterThanOrEqual(text.x + text.width);
  // Where there is room, the text column is the note width.
  expect((await firstLine(page)).width).toBe(760);
  for (const top of [0, 500]) {
    await page.locator(".note-section").evaluate((el, top) => el.scrollTo(0, top), top);
    await expect(details(page).getByRole("button", { name: "Move to Trash…" })).toBeInViewport();
  }
});

test("moving the cursor up a long note keeps it clear of the controls", async ({ page }) => {
  await page.setViewportSize({ width: 1400, height: 500 });
  await openApp(page);
  await newNote(page, `Long note\n${Array.from({ length: 50 }, (_, i) => `Line ${i + 1}`).join("\n")}`);
  for (let i = 0; i < 30; i++) await page.keyboard.press("ArrowUp");
  const head = (await page.locator(".note-head").boundingBox())!;
  const cursorTop = () => page.evaluate(() => getSelection()!.getRangeAt(0).startContainer.parentElement!.closest(".cm-line")!.getBoundingClientRect().top);
  await expect.poll(cursorTop).toBeGreaterThanOrEqual(head.y + head.height);
});

test("Open link shows at the bottom, and the text stays where it is", async ({ page }) => {
  await page.setViewportSize(PHONE);
  await openApp(page);
  await newNote(page, "Quote\nSee https://example.org/roof for more");
  const before = await firstLine(page);
  await editor(page).getByText("https://example.org/roof").click();
  const link = page.getByRole("link", { name: "Open link" });
  await expect(link).toBeInViewport();
  expect((await link.boundingBox())!.y).toBeGreaterThan(before.y + 400);
  expect((await firstLine(page)).y).toBe(before.y);
});

test("sorting the Inbox on a phone leaves out the date, which Details still has", async ({ page }) => {
  await page.setViewportSize(PHONE);
  await openApp(page);
  await newNote(page, "Call the roofer");
  await page.getByRole("navigation", { name: "Sections" }).getByRole("button", { name: /^Inbox/ }).click();
  await expect(page.getByRole("region", { name: "Sort the Inbox" })).toBeVisible();
  await expect(page.locator(".note-day:visible")).toHaveCount(0);
  await openDetails(page);
  await expect(details(page).getByRole("button", { name: "Change date" })).toBeVisible();
});

test("a new note says that it goes to the Inbox, and starting to write does not move the text", async ({ page }) => {
  await page.setViewportSize(PHONE);
  await openApp(page);
  await page.getByRole("button", { name: "New note" }).first().click();
  await expect(page.locator(".note-day:visible")).toHaveText("New note, for the Inbox");
  const before = await firstLine(page);
  await page.keyboard.type("Idea");
  await expect(page.locator("time.note-day:visible")).toHaveCount(1);
  expect((await firstLine(page)).y).toBe(before.y);
});
