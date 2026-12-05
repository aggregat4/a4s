import { expect, type Page } from "@playwright/test";

/** Opens the app and waits until it shows the note list. */
export async function openApp(page: Page): Promise<void> {
  await page.goto("/");
  await expect(page.getByRole("searchbox", { name: "Search notes" })).toBeVisible();
}

/** Writes a note through the capture sheet and saves it. */
export async function capture(page: Page, text: string): Promise<void> {
  await page.getByRole("button", { name: "New note" }).first().click();
  const field = page.getByRole("dialog", { name: "New note" }).getByRole("textbox", { name: "Note text" });
  await field.fill(text);
  await field.press("Control+Enter");
  await expect(page.getByRole("dialog", { name: "New note" })).toBeHidden();
}

/** The open note's editor. */
export function editor(page: Page) {
  return page.locator(".note-editor .cm-content");
}

/** The note card in the list with this title. */
export function card(page: Page, title: string) {
  return page.locator(".note-card").filter({ has: page.locator(".card-title", { hasText: title }) });
}

/** Types at the end of the open note and waits until the edit is saved. */
export async function typeAtEnd(page: Page, text: string): Promise<void> {
  await editor(page).click();
  await page.keyboard.press("Control+End");
  await page.keyboard.type(text);
  await expect(page.getByRole("status").filter({ hasText: "Saved" })).toBeVisible();
}

/** The capture draft's text as stored in IndexedDB, or null. */
export function storedDraft(page: Page): Promise<string | null> {
  return page.evaluate(
    () =>
      new Promise<string | null>((resolve, reject) => {
        const open = indexedDB.open("a4-notes");
        open.onerror = () => reject(open.error);
        open.onsuccess = () => {
          const get = open.result.transaction("drafts").objectStore("drafts").get("capture");
          get.onsuccess = () => {
            open.result.close();
            resolve((get.result as { text: string } | undefined)?.text ?? null);
          };
        };
      }),
  );
}

/** A value the app keeps in its IndexedDB `meta` store, as stored. */
export function storedMeta(page: Page, key: string): Promise<unknown> {
  return page.evaluate(
    (key) =>
      new Promise((resolve, reject) => {
        const open = indexedDB.open("a4-notes");
        open.onerror = () => reject(open.error);
        open.onsuccess = () => {
          const get = open.result.transaction("meta").objectStore("meta").get(key);
          get.onsuccess = () => {
            open.result.close();
            resolve(get.result);
          };
        };
      }),
    key,
  );
}
