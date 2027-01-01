import { expect, test } from "./fixtures";
import { card, editor, newNote, openApp, typeAtEnd } from "./helpers";

test("a new note opens in the note pane, and one without tags goes to the Inbox", async ({ page }) => {
  await openApp(page);
  await page.keyboard.press("n");
  await expect(editor(page)).toBeFocused();
  await expect(page.locator(".note-meta")).toContainText("Without tags it goes to the Inbox");
  await page.keyboard.type("Call the plumber");
  await expect(page.getByRole("status").filter({ hasText: /^Saved$/ })).toBeVisible();
  await expect(card(page, "Call the plumber")).toHaveAttribute("aria-current", "true");
  await newNote(page, "Garden plans\nTomatoes by the wall #house/garden");

  await expect(page.getByRole("button", { name: /Inbox\s*1/ }).first()).toBeVisible();
  await page.getByRole("button", { name: /^Inbox/ }).first().click();
  await expect(card(page, "Call the plumber")).toBeVisible();
  await expect(card(page, "Garden plans")).toHaveCount(0);
});

test("? shows the keyboard shortcuts, and closes them again", async ({ page }) => {
  await openApp(page);
  const dialog = page.getByRole("dialog", { name: "Keyboard shortcuts" });
  await page.keyboard.press("?");
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole("heading", { level: 3 })).toHaveText(["Anywhere", "In the search box", "Sorting the Inbox", "Writer mode", "In a note"]);
  await page.keyboard.press("?");
  await expect(dialog).toBeHidden();

  const button = page.getByRole("button", { name: "Keyboard shortcuts" });
  await button.click();
  await expect(dialog).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();
  await expect(button).toBeFocused();

  // Typing "?" in a note is just text.
  await newNote(page, "Why?");
  await expect(dialog).toBeHidden();
});

test("a new note records when it was started, and where", async ({ page }) => {
  await page.clock.setFixedTime(new Date("2026-11-25T09:14:00+01:00"));
  await openApp(page);
  await newNote(page, "Idea #Work/Planning and `#code`");
  const tags = page.getByRole("list", { name: "Tags" });
  await expect(tags.locator(".tag-link")).toHaveText(["#work/planning"]);
  const meta = page.locator(".note-meta");
  await expect(meta).toContainText(/Created\s*Wed,? 25 Nov 2026,? 09:14/);
  await expect(meta).toContainText("Europe/Brussels");
  await expect(meta).toContainText("All notes");
});

test("a new note left empty leaves nothing behind", async ({ page }) => {
  await openApp(page);
  await page.getByRole("button", { name: "New note" }).first().click();
  await page.keyboard.type("x");
  await page.keyboard.press("Backspace");
  await page.getByRole("button", { name: /^All notes/ }).first().click();
  await page.reload();
  await expect(page.getByText("No notes yet.")).toBeVisible();
  await expect(page.getByRole("button", { name: /All notes\s*0/ })).toBeVisible();
});

test("search finds words as they are typed, with or without accents", async ({ page }) => {
  await openApp(page);
  await newNote(page, "Größe der Hetzner Server\nDisk sizes");
  await newNote(page, "Muesli recipe\nOats and nuts");
  await newNote(page, "Server rack\nNotes on the rack");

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
  await newNote(page, "October note");
  await page.clock.setFixedTime(new Date("2026-11-03T23:30:00+01:00"));
  await newNote(page, "Late on the third");
  await page.clock.setFixedTime(new Date("2026-11-04T08:15:00+01:00"));
  await newNote(page, "Morning of the fourth");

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
  await newNote(page, "First");
  await page.clock.setFixedTime(new Date("2026-11-02T10:00:00+01:00"));
  await newNote(page, "Second");
  await page.locator("body").click({ position: { x: 1, y: 1 } });
  await page.keyboard.press("Escape");

  await page.keyboard.press("j");
  await expect(card(page, "First")).toHaveAttribute("aria-current", "true");
  await page.keyboard.press("k");
  await expect(card(page, "Second")).toHaveAttribute("aria-current", "true");
});

test("inline tags are found in the text and can be added and removed", async ({ page }) => {
  await openApp(page);
  await newNote(page, "Shopping\nMilk and eggs");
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

  // A tag opens its notes.
  await tags.getByRole("button", { name: "#home" }).click();
  await expect(page.getByRole("region", { name: "#home" })).toBeVisible();
  await expect(page.locator(".note-card")).toHaveCount(1);

  // Undo is per note and covers tag changes.
  await editor(page).click();
  await page.keyboard.press("Control+z");
  await expect(editor(page)).toContainText("#errands");
});

test("Enter continues a list and ends it on an empty item", async ({ page }) => {
  await openApp(page);
  await newNote(page, "List");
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
  await newNote(page, "Links\nSee https://example.org/page for more");
  await card(page, "Links").click();
  await expect(page.getByRole("link", { name: "Open link" })).toHaveCount(0);
  await editor(page).getByText("https://example.org/page").click();
  await expect(page.getByRole("link", { name: "Open link" })).toHaveAttribute("href", "https://example.org/page");
});

test("buttons drawn without a background stay readable under the pointer", async ({ page }) => {
  await openApp(page);
  await newNote(page, "Errands #shop");
  const text = await page.evaluate(() => getComputedStyle(document.body).color);
  const colorOf = (button: ReturnType<typeof page.getByRole>) => button.evaluate((el) => getComputedStyle(el).color);
  const tags = page.getByRole("list", { name: "Tags" });
  for (const button of [tags.getByRole("button", { name: "#shop" }), tags.getByRole("button", { name: "Remove tag shop" })]) {
    await button.hover();
    await expect.poll(() => colorOf(button)).toBe(text);
  }

  // On a phone, a tapped button keeps its hover look.
  await page.setViewportSize({ width: 375, height: 812 });
  const notes = page.getByRole("navigation", { name: "Sections" }).getByRole("button", { name: "Notes" });
  await notes.hover();
  await expect.poll(() => colorOf(notes)).toBe(text);
});

test("the save status is a check mark, faint while an edit waits, with its words for screen readers", async ({ page }) => {
  await openApp(page);
  await newNote(page, "Calm");
  const status = page.locator(".note-state .save-status");
  const mark = () => status.evaluate((el) => {
    const before = getComputedStyle(el, "::before");
    return { content: before.content, opacity: Number(before.opacity) };
  });
  await expect(status).toHaveAttribute("data-status", "saved");
  await expect(status).toHaveAttribute("title", "Saved");
  await expect.poll(mark).toEqual({ content: '"✓" / ""', opacity: 1 });

  await page.keyboard.type("!");
  await expect(status).toHaveAttribute("data-status", "unsaved");
  await expect(status).toHaveText("Saving…");
  await expect.poll(async () => (await mark()).opacity).toBeLessThan(1);
  await expect(status).toHaveAttribute("data-status", "saved");
  await expect.poll(async () => (await mark()).opacity).toBe(1);
});

test("beside the list, a note starts with its text, as far below the top of its column as its footer is below the text", async ({ page }) => {
  await page.setViewportSize({ width: 1400, height: 800 });
  await openApp(page);
  const lines = Array.from({ length: 30 }, (_, i) => `Line ${i + 1}`).join("\n");
  await newNote(page, `Long note\n${lines}`);
  const gaps = () =>
    page.evaluate(() => {
      const column = document.querySelector(".note-section")!.getBoundingClientRect();
      const lines = document.querySelectorAll(".note-editor .cm-line");
      const first = lines[0].getBoundingClientRect();
      const last = lines[lines.length - 1].getBoundingClientRect();
      const foot = document.querySelector(".note-foot")!.getBoundingClientRect();
      return { above: Math.round(first.top - column.top), below: Math.round(foot.top - last.bottom) };
    });
  await page.locator(".note-section").evaluate((el) => (el.scrollTop = 0));
  const { above, below } = await gaps();
  expect(below).toBe(above);
});

test("a short note's footer sits at the bottom of its pane, and a click above it writes at the end", async ({ page }) => {
  await page.setViewportSize({ width: 1400, height: 800 });
  await openApp(page);
  await newNote(page, "Short\nnote");
  const section = await page.locator(".note-section").boundingBox();
  const foot = await page.locator(".note-foot").boundingBox();
  const note = await page.locator(".note").evaluate((el) => parseFloat(getComputedStyle(el).paddingBottom));
  expect(Math.round(foot!.y + foot!.height)).toBe(Math.round(section!.y + section!.height - note));
  // The note fits its pane: nothing to scroll sideways.
  expect(await page.locator(".note-section").evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(0);
  // Where there is room, the text column is the note width, padding aside.
  await page.setViewportSize({ width: 1900, height: 800 });
  expect((await page.locator(".note-foot").boundingBox())!.width).toBe(760);
  await page.setViewportSize({ width: 1400, height: 800 });

  await page.mouse.click(section!.x + section!.width / 2, foot!.y - 40);
  await page.keyboard.type("!");
  await expect(editor(page)).toHaveText("Shortnote!");
});
