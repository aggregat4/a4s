import { expect, test } from "./fixtures";
import { editor, newNote, openApp } from "./helpers";
import { acceptComposition, pressWhileComposing } from "./ime";

for (const key of ["Enter", "Escape"] as const) {
  test(`${key} for an input method stays in the search`, async ({ page }) => {
    await openApp(page);
    await newNote(page, "日本の庭");
    const search = page.getByRole("searchbox", { name: "Search notes" });
    await search.click();

    await pressWhileComposing(page, "日本", key);
    // Chromium itself clears a search field on Escape, so only the focus counts.
    await expect(search).toBeFocused();

    // Enter pressed for the app still opens the note.
    await acceptComposition(page, "日本");
    await page.keyboard.press("Enter");
    await expect(editor(page)).toBeFocused();
  });
}

test("Escape for an input method keeps renaming the tag", async ({ page }) => {
  await openApp(page);
  await newNote(page, "Plans #garden");
  await page.getByRole("button", { name: /^#?garden/ }).first().click();
  await page.getByRole("button", { name: "Rename #garden" }).click();
  const name = page.getByLabel(/^New name/);
  await name.fill("");
  await pressWhileComposing(page, "庭", "Escape");
  await expect(name).toHaveValue("庭");
});
