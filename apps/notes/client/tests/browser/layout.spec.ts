/**
 * The page's frame (notes-spec §9): three columns. The sidebar is headed by
 * the wordmark and New note, the list by search; the note starts with its
 * text, and, where it has the window, under the way back. Its actions and
 * status are in its footer.
 */

import { expect, test, type Page } from "./fixtures";
import { editor, newNote, openApp } from "./helpers";

/** The distinct colors in a region of the page, as it is painted. */
async function paintedColors(page: Page, clip: { x: number; y: number; width: number; height: number }): Promise<string[]> {
  const png = (await page.screenshot({ clip })).toString("base64");
  return page.evaluate(async (data) => {
    const image = new Image();
    image.src = `data:image/png;base64,${data}`;
    await image.decode();
    const canvas = new OffscreenCanvas(image.width, image.height);
    const context = canvas.getContext("2d")!;
    context.drawImage(image, 0, 0);
    const pixels = context.getImageData(0, 0, image.width, image.height).data;
    const colors = new Set<string>();
    for (let i = 0; i < pixels.length; i += 4) colors.add(`rgb(${pixels[i]}, ${pixels[i + 1]}, ${pixels[i + 2]})`);
    return [...colors];
  }, png);
}

test("the sidebar and the list are headed by their controls, the note starts with its text and ends with its actions", async ({ page }) => {
  await page.setViewportSize({ width: 1400, height: 800 });
  await openApp(page);
  const sidebar = page.locator(".sidebar");
  await expect(sidebar.getByRole("heading", { level: 1, name: "Notes" })).toBeVisible();
  await expect(sidebar.getByRole("button", { name: "New note" })).toBeVisible();
  const list = page.getByRole("region", { name: "All notes" });
  await expect(list.getByRole("search").getByRole("searchbox", { name: "Search notes" })).toBeVisible();

  await newNote(page, "Heads");
  const noteColumn = page.getByRole("region", { name: "Open note" });
  await expect(noteColumn.locator(".note-head")).toBeHidden();
  const foot = noteColumn.locator(".note-foot");
  await expect(foot.getByRole("status")).toHaveAttribute("data-status", "saved");
  await expect(foot.getByRole("button", { name: "Attach" })).toBeVisible();
  await expect(foot.getByRole("button", { name: "Move to Trash…" })).toBeVisible();
  // The text starts where the search box does.
  const search = (await page.getByRole("search").boundingBox())!;
  const text = (await noteColumn.locator(".cm-line").first().boundingBox())!;
  expect(text.y).toBeLessThan(search.y + search.height);
  // The heads line up across the window.
  const tops = await page.locator(".column-head:visible").evaluateAll((heads) => heads.map((h) => Math.round(h.getBoundingClientRect().top)));
  expect(new Set(tops)).toEqual(new Set([0]));
});

/** Whether the controls kept over a column show an edge. */
async function edged(page: Page, selector: string): Promise<boolean> {
  return page.locator(selector).evaluate((el) => getComputedStyle(el).boxShadow !== "none");
}

test("search stays over the list, flat until notes scroll under it, then with an edge", async ({ page }) => {
  await page.setViewportSize({ width: 1400, height: 500 });
  await openApp(page);
  for (const title of ["One", "Two", "Three", "Four", "Five", "Six"]) {
    await newNote(page, title);
  }
  const tools = ".list-tools";
  expect(await edged(page, tools)).toBe(false);
  const list = page.locator(".list-scroll");
  await list.evaluate((el) => el.scrollTo(0, 200));
  await expect.poll(() => edged(page, tools)).toBe(true);
  await expect(page.getByRole("searchbox", { name: "Search notes" })).toBeInViewport();
  await list.evaluate((el) => el.scrollTo(0, 0));
  await expect.poll(() => edged(page, tools)).toBe(false);
});

test("where the note has the window, the way back stays over it, with an edge once the text scrolls under it", async ({ page }) => {
  await page.setViewportSize({ width: 900, height: 500 });
  await openApp(page);
  const lines = Array.from({ length: 40 }, (_, i) => `Line ${i + 1}`).join("\n");
  await newNote(page, `Long note\n${lines}`);
  const column = page.locator(".note-section");
  await column.evaluate((el) => el.scrollTo(0, 0));
  await expect.poll(() => edged(page, ".note-head")).toBe(false);
  await column.evaluate((el) => el.scrollTo(0, 400));
  await expect.poll(() => edged(page, ".note-head")).toBe(true);
  await expect(page.getByRole("button", { name: "← Notes" })).toBeInViewport();
});

test("where the note has the window, / brings back the list to search, and Back returns to the note", async ({ page }) => {
  await page.setViewportSize({ width: 900, height: 800 });
  await openApp(page);
  await newNote(page, "A note to come back to");
  const search = page.getByRole("searchbox", { name: "Search notes" });
  await expect(search).toBeHidden();

  await page.getByRole("region", { name: "Open note" }).locator(".note-head").click();
  await page.keyboard.press("/");
  await expect(search).toBeFocused();
  await page.goBack();
  await expect(editor(page)).toHaveText("A note to come back to");
  await expect(search).toBeHidden();
});

test("on a phone, the list starts with search, and an open note with the way back", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 760 });
  await openApp(page);
  await expect(page.getByRole("heading", { level: 1, name: "Notes" })).toBeHidden();
  await newNote(page, "On the go");
  await page.getByRole("button", { name: "← Notes" }).click();
  await expect(page.getByRole("searchbox", { name: "Search notes" })).toBeInViewport();
});

// Display scaling puts edges between device pixels, where a line drawn there
// and covered again shows through, as did the shadow of the wordmark's ink
// filter on a background of its own.
for (const scale of [1.25, 1.5]) {
  test.describe(`at ${scale * 100}% display scaling`, () => {
    test.use({ deviceScaleFactor: scale });

    test("no line runs under the wordmark: its column goes on unbroken", async ({ page }) => {
      await openApp(page);
      const head = (await page.locator(".side-head").boundingBox())!;
      const sidebar = await page.locator(".sidebar").evaluate((el) => getComputedStyle(el).backgroundColor);
      // Below the wordmark, short of the column's own edge.
      const below = { x: 0, y: head.y + head.height - 8, width: head.width - 4, height: 8 };
      expect(await paintedColors(page, below)).toEqual([sidebar]);
    });
  });
}

test("the page itself never scrolls: a long note scrolls in its own column", async ({ page }) => {
  await page.setViewportSize({ width: 1400, height: 500 });
  await openApp(page);
  const lines = Array.from({ length: 60 }, (_, i) => `Line ${i + 1}`).join("\n");
  await newNote(page, `Long note\n${lines}`);
  await page.locator(".note-section").evaluate((el) => el.scrollTo(0, 0));
  await page.mouse.move(700, 250);
  await page.mouse.wheel(0, 5000);
  await page.evaluate(() => window.scrollBy(0, 5000));
  expect(await page.evaluate(() => window.scrollY)).toBe(0);
  expect(await page.evaluate(() => document.documentElement.scrollHeight)).toBe(500);
});

// A pull past the end of a column must not carry on to the page: on iOS that
// reloads the app. Playwright cannot pull like a finger, so the test checks
// what stops it.
test("each column keeps its scrolling to itself, so a pull past its top does not reload the page", async ({ page }) => {
  for (const [width, selector] of [
    [390, ".list-scroll"],
    [1400, ".sidebar"],
    [1400, ".note-section"],
  ] as const) {
    await page.setViewportSize({ width, height: 760 });
    await openApp(page);
    if (selector === ".note-section") await newNote(page, "Pulled");
    expect(await page.locator(selector).evaluate((el) => getComputedStyle(el).overscrollBehaviorY), selector).toBe("contain");
  }
});

/**
 * Shows the page as an app opened from the Home Screen, or in a tab. Chromium
 * cannot emulate display-mode, so this applies, or withdraws, the page's own
 * rules for it.
 */
async function standalone(page: Page, on: boolean): Promise<void> {
  const applied = await page.evaluate((on) => {
    const rules = Array.from(document.styleSheets).flatMap((sheet) => Array.from(sheet.cssRules));
    const standaloneRules = rules.filter((rule): rule is CSSMediaRule => rule instanceof CSSMediaRule && rule.cssText.includes("--top-inset:"));
    for (const rule of standaloneRules) rule.media.mediaText = on ? "all" : "(display-mode: standalone)";
    return standaloneRules.length;
  }, on);
  expect(applied).toBeGreaterThan(0);
}

// iOS 26 blurs what lies just under the status bar of an app opened from the
// Home Screen, and a page cannot turn that off. The controls at the top of
// each column start below it, on a band of the column's own background.
test("opened from the Home Screen, the controls at the top of each column start below the status bar's blur", async ({ page }) => {
  const tops = async (): Promise<number[]> =>
    page.locator(".column-head:visible > *:first-child").evaluateAll((els) => els.map((el) => Math.round(el.getBoundingClientRect().top)));
  for (const width of [390, 900, 1400]) {
    await page.setViewportSize({ width, height: 760 });
    await openApp(page);
    if (width === 900) await newNote(page, "Gap");
    await standalone(page, false);
    const inTab = await tops();
    await standalone(page, true);
    const inApp = await tops();
    expect(inApp.length, `${width}px`).toBe(inTab.length);
    inApp.forEach((top, i) => expect(top - inTab[i], `${width}px, head ${i}`).toBeGreaterThanOrEqual(16));
    // The heads still line up, and the band above them is their column's.
    expect(new Set(await page.locator(".column-head:visible").evaluateAll((h) => h.map((el) => Math.round(el.getBoundingClientRect().top)))), `${width}px`).toEqual(new Set([0]));
  }
});
