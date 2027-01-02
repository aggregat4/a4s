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

test("writer mode holds the line being written near the middle, and Escape leaves it", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await openApp(page);
  await newNote(page, `Long note\n${"\nA line of it.\n".repeat(30)}`);
  await page.getByRole("button", { name: "Write", exact: true }).click();
  await expect(editor(page)).toBeFocused();
  await expect(page.locator(".note-head")).toBeHidden();
  await page.keyboard.type("The last one");
  const last = page.locator(".cm-line").filter({ hasText: "The last one" });
  const height = () => last.evaluate((el) => (el.getBoundingClientRect().top + el.getBoundingClientRect().bottom) / 2 / innerHeight);
  await expect.poll(height).toBeCloseTo(0.45, 1);
  await expect(last).toHaveClass(/cm-writing-line/);
  await page.keyboard.press("Escape");
  // A phone shows the note again, and not the list.
  await expect(page.locator(".note-head")).toBeVisible();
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
