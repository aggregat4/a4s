/**
 * The few things that depend on the browser, run in Firefox and WebKit every
 * night. The fixtures also check that the Content-Security-Policy, Trusted
 * Types included, blocks nothing the app does.
 */

import { expect, test } from "../browser/fixtures";
import { attach, editor, newNote, noteImages, openApp, PNG } from "../browser/helpers";

test("a note with attachments is saved and shown again after a reload", async ({ page }) => {
  await openApp(page);
  await newNote(page, "Browser smoke\n");
  await attach(page, { name: "Garden.png", mimeType: "image/png", buffer: PNG });
  await attach(page, { name: "Memo.m4a", mimeType: "audio/mp4", buffer: Buffer.from("not really audio") });
  await expect(page.locator("audio.cm-file-preview")).toBeVisible();
  await expect(page.getByRole("status").filter({ hasText: /^Saved$/ })).toBeVisible();

  await page.reload();
  await expect(editor(page)).toContainText("Browser smoke");
  await expect.poll(() => noteImages(page).evaluate((img: HTMLImageElement) => img.naturalWidth)).toBe(1);
  await expect(page.locator("audio.cm-file-preview")).toBeVisible();
});

test("the service worker is registered", async ({ page }) => {
  await openApp(page);
  expect(await page.evaluate(async () => (await navigator.serviceWorker.ready).active?.scriptURL)).toMatch(/\/sw\.js$/);
});

test("the browser refuses a plain string as markup", async ({ page, blocked }) => {
  await openApp(page);
  const error = await page.evaluate(() => {
    try {
      document.createElement("div").innerHTML = "<b>markup</b>";
      return "none";
    } catch (err) {
      return (err as Error).name;
    }
  });
  expect(error).toBe("TypeError");
  await expect.poll(() => blocked.length).toBeGreaterThan(0);
  blocked.length = 0;
});
