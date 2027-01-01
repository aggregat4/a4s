/**
 * Writer mode (notes-spec §9): the open note alone. While typing, only the
 * text shows; moving the pointer, scrolling or touching brings the controls
 * back.
 */

import { expect, test, type Page } from "./fixtures";
import { card, editor, newNote, openApp, pushed, syncNow, typeAtEnd } from "./helpers";
import { acceptComposition, pressWhileComposing } from "./ime";

const WIDE = { width: 1400, height: 800 };
const PHONE = { width: 390, height: 760 };
const LINES = Array.from({ length: 40 }, (_, i) => `Paragraph ${i + 1}.`).join("\n\n");

const write = (page: Page) => page.getByRole("button", { name: "Write", exact: true });
const controls = (page: Page) => page.getByRole("region", { name: "Writer mode" });
const line = (page: Page, text: string) => page.locator(".cm-line").filter({ hasText: text }).first();
const path = (page: Page) => new URL(page.url()).pathname;
const color = (page: Page, text: string) => line(page, text).evaluate((el) => getComputedStyle(el).color);

/** Where the cursor's line is, as a part of the window's height. */
function writingHeight(page: Page): Promise<number> {
  return page.evaluate(() => {
    const range = getSelection()!.getRangeAt(0);
    const node = range.startContainer;
    const rect = (node instanceof Element ? node : node.parentElement!).closest(".cm-line")!.getBoundingClientRect();
    return (rect.top + rect.bottom) / 2 / innerHeight;
  });
}

/** Whether the controls show, which fade rather than leave the page. */
async function expectControls(page: Page, shown: boolean): Promise<void> {
  await expect(page.locator(".writer-words")).toHaveCSS("opacity", shown ? "1" : "0");
}

test("Write leaves only the note on the screen, and Escape brings the app back with the cursor and undo kept", async ({ page }) => {
  await page.setViewportSize(WIDE);
  await openApp(page);
  await newNote(page, "Truing a wheel\n\nSmall moves.");
  const note = path(page);
  await page.keyboard.press("ArrowLeft");

  await write(page).click();
  await expect(editor(page)).toBeFocused();
  expect(path(page)).toBe(`${note}/write`);
  for (const gone of [".sidebar", ".list-pane", ".note-foot", ".note-head"]) await expect(page.locator(gone)).toBeHidden();
  await expectControls(page, false);

  await page.keyboard.type(" and patience");
  await expect(editor(page)).toContainText("Small moves and patience.");
  await page.keyboard.press("Escape");
  await expect(page.locator(".list-pane")).toBeVisible();
  await expect(page.locator(".note-foot")).toBeVisible();
  await expect.poll(() => path(page)).toBe(note);
  await expect(editor(page)).toBeFocused();
  await page.keyboard.type("!");
  await expect(editor(page)).toContainText("Small moves and patience!.");
  await page.keyboard.press("Control+z");
  await expect(editor(page)).not.toContainText("!");
});

test("Write takes no room from the note and stays while the note scrolls", async ({ page }) => {
  for (const size of [{ width: 1120, height: 500 }, { width: 1400, height: 500 }, { width: 1900, height: 500 }]) {
    await page.setViewportSize(size);
    await openApp(page);
    await newNote(page, `Long note\n\n${"word ".repeat(80)}\n\n${LINES}`);
    await page.locator(".note-section").evaluate((el) => el.scrollTo(0, 0));
    const text = (await editor(page).boundingBox())!;
    const button = (await write(page).boundingBox())!;
    expect(button.x, `${size.width}px`).toBeGreaterThanOrEqual(text.x + text.width);
    expect(text.y).toBeLessThan(30);
    await page.locator(".note-section").evaluate((el) => el.scrollTo(0, 400));
    expect((await write(page).boundingBox())!.y).toBe(button.y);
  }
});

test("leaving twice at once is one step back", async ({ page }) => {
  await page.setViewportSize(WIDE);
  await openApp(page);
  await newNote(page, "Plans");
  const note = path(page);
  await write(page).click();
  await page.evaluate(() => {
    const back = document.querySelector<HTMLButtonElement>(".writer-back")!;
    back.click();
    back.click();
  });
  await expect(page.locator(".list-pane")).toBeVisible();
  // A second step would leave the note for the list right after.
  await page.evaluate(() => new Promise((done) => setTimeout(done, 200)));
  expect(path(page)).toBe(note);
});

test("without an open note, there is nothing to write in, and w starts a new one", async ({ page }) => {
  await page.setViewportSize(WIDE);
  await openApp(page);
  await expect(write(page)).toBeHidden();
  await page.keyboard.press("w");
  await expect(editor(page)).toBeFocused();
  await page.keyboard.type("Straight to it");
  await expect(editor(page)).toHaveText("Straight to it");
  await page.keyboard.press("Escape");
  await expect(card(page, "Straight to it")).toBeVisible();
  await expect(editor(page)).toHaveText("Straight to it");
});

test("while typing, Ctrl+Shift+Enter starts and leaves writer mode without changing the text", async ({ page }) => {
  await page.setViewportSize(WIDE);
  await openApp(page);
  await newNote(page, "Plans");
  await page.keyboard.press("Control+Shift+Enter");
  await expect(page.locator(".list-pane")).toBeHidden();
  await page.keyboard.press("Control+Shift+Enter");
  await expect(page.locator(".list-pane")).toBeVisible();
  await expect(page.locator(".cm-line")).toHaveCount(1);
});

test("Back leaves writer mode, Forward returns, and a reload stays in it", async ({ page }) => {
  await page.setViewportSize(WIDE);
  await openApp(page);
  await newNote(page, "Plans\n\nMore");
  const note = path(page);
  await write(page).click();
  await page.goBack();
  await expect(page.locator(".list-pane")).toBeVisible();
  await page.goForward();
  await expect(page.locator(".list-pane")).toBeHidden();

  await page.reload();
  await expect(editor(page)).toBeFocused();
  await expect(page.locator(".list-pane")).toBeHidden();
  // A note not written in yet goes on at its end.
  await page.keyboard.type(" of it");
  await expect(editor(page)).toContainText("More of it");
  await page.keyboard.press("Escape");
  await expect.poll(() => path(page)).toBe(note);
  await expect(page.locator(".list-pane")).toBeVisible();
});

test("a bookmark of writer mode can be left, also for a note this device does not have", async ({ page, context }) => {
  await page.setViewportSize(WIDE);
  await openApp(page);
  await newNote(page, "Bookmarked");
  const note = path(page);
  const other = await context.newPage();
  await other.setViewportSize(WIDE);
  await other.goto(`${note}/write`);
  await expect(editor(other)).toBeFocused();
  await other.keyboard.press("Escape");
  await expect.poll(() => path(other)).toBe(note);
  await expect(other.locator(".list-pane")).toBeVisible();

  await other.goto("/notes/01JDE2Q7K0000000000000000A/write");
  await expect(other.getByText("This note is not on this device.")).toBeVisible();
  await expectControls(other, true);
  await controls(other).getByRole("button", { name: "← Notes" }).click();
  await expect(other.locator(".list-pane")).toBeVisible();
});

test("the paragraph being written stays bright, all of the text once the pointer moves", async ({ page }) => {
  await page.setViewportSize(WIDE);
  await page.emulateMedia({ reducedMotion: "reduce" });
  await openApp(page);
  await newNote(page, "Title\nFirst part. Second part.\n\nLast one.");
  const bright = await color(page, "First part");
  await write(page).click();
  await page.keyboard.type(" More.");
  expect(await color(page, "Last one")).toBe(bright);
  expect(await color(page, "First part")).not.toBe(bright);
  await page.keyboard.press("ArrowUp");
  await page.keyboard.press("ArrowUp");
  // The title is a paragraph of its own, with text right below it.
  expect(await color(page, "First part")).toBe(bright);
  expect(await color(page, "Title")).not.toBe(bright);
  expect(await color(page, "Last one")).not.toBe(bright);

  await page.mouse.move(300, 300);
  await page.mouse.move(500, 400);
  await expectControls(page, true);
  for (const text of ["Title", "First part", "Last one"]) expect(await color(page, text)).toBe(bright);
  await page.keyboard.type("x");
  await expectControls(page, false);
});

test("Focus and Typeface are chosen in the controls and kept on the device", async ({ page }) => {
  await page.setViewportSize(WIDE);
  await page.emulateMedia({ reducedMotion: "reduce" });
  await openApp(page);
  await newNote(page, "Title\n\nFirst part. Second part.");
  const bright = await color(page, "First part");
  await write(page).click();
  // Reached with the keyboard, the controls show too.
  await controls(page).getByLabel("Focus").focus();
  await expectControls(page, true);
  await controls(page).getByLabel("Focus").selectOption("Sentence");
  await controls(page).getByLabel("Typeface").selectOption("Serif");
  await expect(editor(page)).toHaveCSS("font-family", /serif/);
  await editor(page).focus();
  await page.keyboard.type(" Third");
  const sentence = page.locator(".cm-writing-sentence");
  await expect(sentence).toHaveText("Third");
  await expect(sentence).toHaveCSS("color", bright);
  expect(await color(page, "First part")).not.toBe(bright);

  await page.reload();
  await expect(controls(page).getByLabel("Focus")).toHaveValue("sentence");
  await expect(controls(page).getByLabel("Typeface")).toHaveValue("serif");
  await page.keyboard.press("Escape");
  await expect(editor(page)).not.toHaveCSS("font-family", /ui-serif/);
});

test("the line being written is held near the middle, and a click or another device moves nothing", async ({ page, newDevice }) => {
  await page.setViewportSize(WIDE);
  await page.emulateMedia({ reducedMotion: "reduce" });
  await openApp(page);
  await newNote(page, `Long note\n\n${LINES}`);
  await write(page).click();
  await expect.poll(() => writingHeight(page)).toBeCloseTo(0.45, 1);
  await page.keyboard.type("\n\nOne more");
  await expect.poll(() => writingHeight(page)).toBeCloseTo(0.45, 1);
  for (let i = 0; i < 20; i++) await page.keyboard.press("ArrowUp");
  await expect.poll(() => writingHeight(page)).toBeCloseTo(0.45, 1);
  await pushed(page);

  const section = page.locator(".note-section");
  const scrolled = () => section.evaluate((el) => el.scrollTop);
  const before = await scrolled();
  const box = (await page.locator(".cm-line:visible").filter({ hasText: "Paragraph 34." }).boundingBox())!;
  await page.mouse.click(box.x + 20, box.y + box.height / 2);
  expect(await scrolled()).toBe(before);

  const other = await newDevice();
  await openApp(other);
  await card(other, "Long note").click();
  await typeAtEnd(other, " from afar");
  await pushed(other);
  await syncNow(page);
  // The end of the note may not be drawn here, so its word count tells.
  await expect(page.locator(".writer-words")).toContainText("86 words");
  expect(await scrolled()).toBe(before);
});

test("keys of the list and the Inbox do nothing in writer mode", async ({ page }) => {
  await page.setViewportSize(WIDE);
  await openApp(page);
  await newNote(page, "Keep me");
  await page.getByRole("navigation", { name: "Notes" }).getByRole("button", { name: /^Inbox/ }).click();
  await page.keyboard.press("w");
  await expect(editor(page)).toBeFocused();
  // Somewhere outside the text, where d would move the note to Trash.
  await controls(page).getByRole("button", { name: "← Notes" }).focus();
  for (const key of ["d", "f", "n", "j", "/", "?"]) await page.keyboard.press(key);
  await expect(page.locator(".list-pane")).toBeHidden();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await page.keyboard.press("Escape");
  await expect(write(page)).toBeFocused();
  await expect(card(page, "Keep me")).toBeVisible();
  await expect(page.getByText("This note is in Trash.")).toHaveCount(0);
});

test("a save that fails is said even while typing", async ({ page }) => {
  await page.setViewportSize(WIDE);
  await openApp(page);
  await newNote(page, "Careful");
  await write(page).click();
  await page.evaluate(() => {
    IDBDatabase.prototype.transaction = () => {
      throw new DOMException("full", "QuotaExceededError");
    };
  });
  await page.keyboard.type(" now");
  const failed = controls(page).getByRole("status");
  await expect(failed).toHaveText("Not saved yet. Trying again…");
  await page.keyboard.type(" and then");
  await expectControls(page, false);
  await expect(failed).toHaveCSS("opacity", "1");
});

test("words written since writer mode started are counted", async ({ page }) => {
  await page.setViewportSize(WIDE);
  await openApp(page);
  await newNote(page, "Two words");
  await write(page).click();
  await expect(page.locator(".writer-words")).toHaveText("2 words");
  await page.keyboard.type(" and three more");
  await expect(page.locator(".writer-words")).toHaveText("5 words · 3 new");
});

test("Escape for an input method stays in writer mode", async ({ page }) => {
  await page.setViewportSize(WIDE);
  await openApp(page);
  await newNote(page, "Notes");
  await write(page).click();
  await pressWhileComposing(page, "庭", "Escape");
  await expect(page.locator(".list-pane")).toBeHidden();
  await acceptComposition(page, "庭");
  await page.keyboard.press("Escape");
  await expect(page.locator(".list-pane")).toBeVisible();
});

test("on a phone, Done takes the place of Write, and shows while typing", async ({ page }) => {
  await page.setViewportSize(PHONE);
  await openApp(page);
  await newNote(page, `On the go\n\n${LINES}`);
  const was = (await write(page).boundingBox())!;
  await write(page).click();
  await expect(editor(page)).toBeFocused();
  await page.keyboard.type(" x");
  await expectControls(page, false);
  const done = page.getByRole("button", { name: "Done" });
  await expect(done).toBeInViewport();
  // The pointer is still where Write was; Done stays quiet under it.
  await expect(done).toHaveCSS("background-color", await page.locator(".note-section").evaluate((el) => getComputedStyle(el).backgroundColor));
  const is = (await done.boundingBox())!;
  expect(is.x + is.width).toBe(was.x + was.width);
  expect(Math.abs(is.y + is.height / 2 - (was.y + was.height / 2))).toBeLessThan(2);
  await expect(page.getByRole("navigation", { name: "Sections" })).toBeHidden();

  await page.locator(".note-pane").dispatchEvent("touchmove");
  await expectControls(page, true);
  await expect(controls(page).getByLabel("Focus")).toBeHidden();
  await controls(page).getByRole("button", { name: "Options" }).click();
  await expect(controls(page).getByLabel("Focus")).toBeVisible();
  await expect(controls(page).getByLabel("Typeface")).toBeInViewport();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(PHONE.width);

  await done.click();
  await expect(write(page)).toBeFocused();
  await expect(page.getByRole("button", { name: "← Notes" })).toBeVisible();
});

// Playwright has no on-screen keyboard. It covers the page without making it
// smaller, which only the visual viewport tells, so the test says so there.
test("above a phone's keyboard, Done and the line being written can be seen", async ({ page }) => {
  await page.setViewportSize(PHONE);
  await page.emulateMedia({ reducedMotion: "reduce" });
  await openApp(page);
  await newNote(page, `On the go\n\n${LINES}`);
  await write(page).click();
  await page.evaluate(() => {
    Object.defineProperty(visualViewport!, "height", { get: () => 420, configurable: true });
    Object.defineProperty(visualViewport!, "offsetTop", { get: () => 40, configurable: true });
    visualViewport!.dispatchEvent(new Event("resize"));
  });
  const section = page.locator(".note-section");
  await expect.poll(() => section.evaluate((el) => el.getBoundingClientRect().toJSON() as { top: number; bottom: number })).toMatchObject({ top: 40, bottom: 460 });
  const done = (await page.getByRole("button", { name: "Done" }).boundingBox())!;
  expect(done.y).toBeGreaterThanOrEqual(40);
  await expect.poll(async () => Math.abs((await writingHeight(page)) * PHONE.height - (40 + 0.45 * 420))).toBeLessThan(20);
});
