import { expect, type Page } from "@playwright/test";

/** Opens the app and waits until it shows the note list. */
export async function openApp(page: Page): Promise<void> {
  await page.goto("/");
  await expect(page.getByRole("searchbox", { name: "Search notes" })).toBeVisible();
}

/** Writes a new note and waits until it is saved. */
export async function newNote(page: Page, text: string): Promise<void> {
  await page.getByRole("button", { name: "New note" }).first().click();
  await expect(editor(page)).toBeFocused();
  await page.keyboard.type(text);
  await expect(page.getByRole("status").filter({ hasText: /^Saved$/ })).toBeVisible();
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
  await expect(page.getByRole("status").filter({ hasText: /^Saved$/ })).toBeVisible();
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

/** The number of saved changes waiting to be pushed. */
export function outboxCount(page: Page): Promise<number> {
  return page.evaluate(
    () =>
      new Promise<number>((resolve, reject) => {
        const open = indexedDB.open("a4-notes");
        open.onerror = () => reject(open.error);
        open.onsuccess = () => {
          const count = open.result.transaction("outbox").objectStore("outbox").count();
          count.onsuccess = () => {
            open.result.close();
            resolve(count.result);
          };
        };
      }),
  );
}

/** Waits until the server has every change this device saved. */
export async function pushed(page: Page): Promise<void> {
  await expect.poll(() => outboxCount(page)).toBe(0);
}

/** Syncs now, as the app does when it comes back to the foreground. */
export async function syncNow(page: Page): Promise<void> {
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
}
