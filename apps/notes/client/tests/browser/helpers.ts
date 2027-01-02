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

/** The open note's details: the card, as the region around it takes no room. */
export function details(page: Page) {
  return page.getByRole("region", { name: "Details" }).locator(".details-panel");
}

/** Opens the open note's details: its tags, metadata and Move to Trash. */
export async function openDetails(page: Page): Promise<void> {
  await page.getByRole("button", { name: "Details" }).click();
  await expect(details(page)).toBeVisible();
}

/** Moves the open note to Trash from its details. */
export async function moveToTrash(page: Page): Promise<void> {
  await openDetails(page);
  await page.getByRole("button", { name: "Move to Trash…" }).click();
  await page.getByRole("button", { name: "Move to Trash", exact: true }).click();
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

/** A real 1×1 PNG. */
export const PNG = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==", "base64");

/** Adds a file to the open note with the Attach control, and waits until the note is saved. */
export async function attach(page: Page, file: { name: string; mimeType: string; buffer: Buffer }): Promise<void> {
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Attach" }).click();
  await (await chooser).setFiles(file);
  await expect(editor(page)).toContainText(`](attachments/`);
  await expect(page.getByRole("status").filter({ hasText: /^Saved$/ })).toBeVisible();
}

/** The images shown in the open note. */
export function noteImages(page: Page) {
  return page.locator(".note-editor .cm-attachment img");
}

/** Waits until the open note shows its image, decoded: an image that actually opens. */
export async function imageOpens(page: Page): Promise<void> {
  await expect.poll(() => noteImages(page).evaluate((img: HTMLImageElement) => img.naturalWidth)).toBe(1);
}

/** The server's latest sequence for the signed-in user. */
export function latest(page: Page): Promise<number> {
  return page.evaluate(async () => ((await (await fetch("/sync/pull?since=0")).json()) as { latest: number }).latest);
}

/** Restores the user's data from a backup taken at server sequence `keep`, as the dev-mode server simulates it. */
export async function restore(page: Page, keep: number): Promise<void> {
  const status = await page.evaluate(async (keep) => (await fetch(`/dev/restore?keep=${keep}`, { method: "POST" })).status, keep);
  expect(status).toBe(204);
}

/** Waits until the device has recovered and synced in the server's new generation. */
export async function recovered(page: Page, oldGeneration: string): Promise<void> {
  await expect.poll(async () => ((await storedMeta(page, "syncCursor")) as { generation: string } | undefined)?.generation).not.toBe(oldGeneration);
}
