import { expect, test } from "./fixtures";
import { editor, openApp } from "./helpers";
import type { Page } from "@playwright/test";

// Heading and list markers hang in the margin, and list items wrap under
// their text, not under their markers (notes-spec §7).

/** Writes a new note in one input, so Enter does not continue its lists. */
async function newNote(page: Page, text: string): Promise<void> {
  await page.getByRole("button", { name: "New note" }).first().click();
  await expect(editor(page)).toBeFocused();
  await page.keyboard.insertText(text);
  await expect(page.getByRole("status").filter({ hasText: /^Saved$/ })).toBeVisible();
}

const LONG = "a long item that runs on and on, ".repeat(10).trim();

/**
 * Where the rows of a note line start, in pixels from the left: of the line
 * starting with `lineStart`, from its `offset`th character on.
 */
function rowStarts(page: Page, lineStart: string, offset: number): Promise<number[]> {
  return page.evaluate(
    ([lineStart, offset]) => {
      const line = [...document.querySelectorAll(".note-editor .cm-line")].find((l) => l.textContent!.startsWith(lineStart));
      if (!line) throw new Error(`no line starts with ${lineStart}`);
      const walker = document.createTreeWalker(line, NodeFilter.SHOW_TEXT);
      let left = offset;
      let node = walker.nextNode() as Text | null;
      while (node && left >= node.length) {
        left -= node.length;
        node = walker.nextNode() as Text | null;
      }
      const range = document.createRange();
      range.setStart(node!, left);
      range.setEnd(line, line.childNodes.length);
      const rows = new Map<number, number>();
      for (const r of range.getClientRects()) {
        if (r.width === 0) continue;
        const top = Math.round(r.top);
        rows.set(top, Math.min(rows.get(top) ?? Infinity, Math.round(r.left)));
      }
      return [...rows.entries()].sort((a, b) => a[0] - b[0]).map(([, x]) => x);
    },
    [lineStart, offset] as const,
  );
}

test("a list item that wraps continues under its text, not under its marker", async ({ page }) => {
  await page.setViewportSize({ width: 1400, height: 800 });
  await openApp(page);
  await newNote(page, `Lists\n- ${LONG}\n\n9. short\n10. ${LONG}\n\n- [ ] ${LONG}\n  - ${LONG}`);

  const bullet = await rowStarts(page, "- a long", 2);
  const ordered = await rowStarts(page, "10. a long", 4);
  const task = await rowStarts(page, "- [ ] a long", 6);
  const nested = await rowStarts(page, "  - a long", 4);
  for (const rows of [bullet, ordered, task, nested]) {
    expect(rows.length).toBeGreaterThan(1);
    expect(new Set(rows).size, JSON.stringify(rows)).toBe(1);
  }
  // The items of a numbered list start their text at the same place.
  expect(await rowStarts(page, "9. short", 3)).toEqual([ordered[0]]);
  // A nested item moves in by a bullet's width.
  expect(nested[0]).toBeGreaterThan(bullet[0]);
  // Where the pane has a margin, the markers sit in it: the items' text
  // starts where the body text does.
  const body = (await rowStarts(page, "Lists", 0))[0];
  for (const rows of [bullet, ordered, task]) expect(rows[0]).toBe(body);
  expect((await rowStarts(page, "- a long", 0))[0]).toBeLessThan(body);

  // On a phone there is no margin: the markers stay in the line.
  await page.setViewportSize({ width: 375, height: 812 });
  await expect.poll(async () => (await rowStarts(page, "- a long", 0))[0]).toBe((await rowStarts(page, "Lists", 0))[0]);
});

test("heading markers hang in the margin, where the note pane has room", async ({ page }) => {
  await page.setViewportSize({ width: 1400, height: 800 });
  await openApp(page);
  await newNote(page, "# Big title\n## Section\nBody text");

  const body = (await rowStarts(page, "Body", 0))[0];
  expect((await rowStarts(page, "# Big", 2))[0]).toBe(body);
  expect((await rowStarts(page, "## Section", 3))[0]).toBe(body);
  expect((await rowStarts(page, "## Section", 0))[0]).toBeLessThan(body);

  // On a phone there is no margin to hang them in: they stay in the line.
  await page.setViewportSize({ width: 375, height: 812 });
  await expect.poll(async () => (await rowStarts(page, "## Section", 0))[0]).toBe((await rowStarts(page, "Body", 0))[0]);
});

test("the cursor moves through hanging markers as through any text", async ({ page }) => {
  await page.setViewportSize({ width: 1400, height: 800 });
  await openApp(page);
  await newNote(page, "Markers\n## Section\n- item");

  await page.keyboard.press("Home");
  await page.keyboard.press("ArrowRight");
  await page.keyboard.press("ArrowRight");
  await page.keyboard.type("Y");
  await page.keyboard.press("ArrowUp");
  await page.keyboard.press("Home");
  await page.keyboard.press("ArrowRight");
  await page.keyboard.press("ArrowRight");
  await page.keyboard.press("ArrowRight");
  await page.keyboard.type("Z");
  await expect(editor(page)).toHaveText("Markers## ZSection- Yitem");
});
