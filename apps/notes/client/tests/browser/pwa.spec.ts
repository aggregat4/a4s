/**
 * The installed app (notes-spec §5.6, §5.7): manifest, offline app shell,
 * persistent storage and the Home Screen hint on iOS and iPadOS.
 */

import { expect, test, type Page } from "./fixtures";
import { card, newNote, openApp, storedMeta } from "./helpers";

test("the manifest makes the app installable", async ({ page }) => {
  const response = await page.goto("/manifest.json");
  expect(response?.status()).toBe(200);
  const manifest = await response!.json();
  expect(manifest).toMatchObject({ name: "A4 Notes", short_name: "Notes", display: "standalone", start_url: "/", scope: "/" });
  for (const icon of manifest.icons as { src: string }[]) {
    const r = await page.request.get(new URL(icon.src, response!.url()).href);
    expect(r.status(), icon.src).toBe(200);
  }
  expect(manifest.shortcuts).toMatchObject([{ name: "New note", url: "/new" }]);
});

test("the New note shortcut opens the app at a new note, in place of its own address", async ({ page }) => {
  await page.goto("/new");
  await expect(page.locator(".note-editor .cm-content")).toBeFocused();
  await expect.poll(() => new URL(page.url()).pathname).toMatch(/^\/notes\//);
  await page.keyboard.type("Shared idea");
  await expect(card(page, "Shared idea")).toBeVisible();
  await expect(page.locator(".note-meta")).toContainText("All notes");
});

/** Waits until the service worker controls the page and has cached the app. */
async function controlledBySw(page: Page): Promise<void> {
  await page.evaluate(() => navigator.serviceWorker.ready);
  await page.reload();
  await expect.poll(() => page.evaluate(() => navigator.serviceWorker.controller !== null)).toBe(true);
}

test("the app opens without a network connection", async ({ page, context }) => {
  await openApp(page);
  await newNote(page, "Written online");
  await controlledBySw(page);
  expect(await page.evaluate(() => caches.keys())).toEqual([expect.stringMatching(/^a4-notes-[0-9a-f]{16}$/)]);

  await context.setOffline(true);
  await page.reload();
  await expect(card(page, "Written online")).toBeVisible();
  await newNote(page, "Written offline");
  await expect(card(page, "Written offline")).toBeVisible();
  // Every address of the app opens offline, with its assets (notes-spec §9).
  await page.goto("/inbox?q=written");
  await expect(card(page, "Written offline")).toBeVisible();
});

test("persistent storage is requested at start-up", async ({ page }) => {
  await openApp(page);
  await expect
    .poll(async () => typeof (await storedMeta(page, "storagePersisted")))
    .toBe("boolean");
});

test("a desktop browser gets no Home Screen hint", async ({ page }) => {
  await openApp(page);
  await expect(page.getByRole("complementary", { name: "Keep your notes on this device" })).toHaveCount(0);
});

test.describe("on an iPhone", () => {
  test.use({
    userAgent:
      "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1",
    viewport: { width: 390, height: 844 },
    hasTouch: true,
    isMobile: true,
  });

  test("a Safari tab suggests adding the app to the Home Screen until dismissed", async ({ page }) => {
    await openApp(page);
    const hint = page.getByRole("complementary", { name: "Keep your notes on this device" });
    await expect(hint).toContainText("Add to Home Screen");
    await hint.getByRole("button", { name: "Dismiss" }).click();
    await expect(hint).toHaveCount(0);
    // Dismissing shows no status; reload once it is stored.
    await expect.poll(() => storedMeta(page, "homeScreenHintDismissed")).toBe(true);
    await page.reload();
    await expect(page.getByRole("searchbox", { name: "Search notes" })).toBeVisible();
    await expect(hint).toHaveCount(0);
  });
});
