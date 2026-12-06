/**
 * Attachments in notes (notes-spec §11): added by paste, drop or the Attach
 * control, shown below their line, and synced to other devices.
 */

import { expect, test } from "./fixtures";
import { attach, card, editor, newNote, noteImages as image, openApp, PNG, pushed } from "./helpers";
import type { Page } from "@playwright/test";

const placeholder = (page: Page) => page.locator(".note-editor .cm-attachment-missing");
const fileBox = (page: Page) => page.locator(".note-editor .cm-file");

/** Pastes (or drops) a file into the editor, as the browser does from the clipboard. */
async function sendFile(page: Page, kind: "paste" | "drop", file: { name: string; type: string; base64: string }): Promise<void> {
  await page.locator(".note-editor .cm-content").evaluate(
    (el, { kind, file }) => {
      const bytes = Uint8Array.from(atob(file.base64), (c) => c.charCodeAt(0));
      const data = new DataTransfer();
      data.items.add(new File([bytes], file.name, { type: file.type }));
      const rect = el.getBoundingClientRect();
      const event =
        kind === "paste"
          ? new ClipboardEvent("paste", { clipboardData: data, bubbles: true, cancelable: true })
          : new DragEvent("drop", { dataTransfer: data, bubbles: true, cancelable: true, clientX: rect.left + 5, clientY: rect.bottom - 5 });
      el.dispatchEvent(event);
    },
    { kind, file },
  );
}

/** Waits until the note's edits are saved. */
async function saved(page: Page): Promise<void> {
  await expect(page.getByRole("status").filter({ hasText: /^Saved$/ })).toBeVisible();
}

const png = { name: "garden.png", type: "image/png", base64: PNG.toString("base64") };

test("a pasted image is saved with the note, shown below its line, and reaches another device", async ({ page, newDevice }) => {
  await openApp(page);
  await newNote(page, "Garden plans\n");
  await sendFile(page, "paste", png);
  await expect(editor(page)).toContainText(/!\[garden\]\(attachments\/[0-9a-f]{64}\.png\)/);
  await expect(image(page)).toBeVisible();
  await expect.poll(() => image(page).evaluate((img: HTMLImageElement) => img.naturalWidth)).toBe(1);
  await expect(image(page)).toHaveAttribute("alt", "garden");
  // Typing does not make the image load again.
  const shown = await image(page).elementHandle();
  await page.keyboard.type(" more");
  expect(await shown!.evaluate((img) => img.isConnected)).toBe(true);
  await saved(page);
  await pushed(page);

  const other = await newDevice();
  await openApp(other);
  await card(other, "Garden plans").click();
  await expect(image(other)).toBeVisible();
  await expect.poll(() => image(other).evaluate((img: HTMLImageElement) => img.naturalWidth)).toBe(1);
});

test("a dropped file and one chosen with Attach go on a line of their own", async ({ page }) => {
  await openApp(page);
  await newNote(page, "Trip");
  await sendFile(page, "drop", png);
  await expect(image(page)).toBeVisible();

  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Attach" }).click();
  await (await chooser).setFiles({ name: "Report.PDF", mimeType: "application/pdf", buffer: Buffer.from("%PDF-1.4 a report") });
  await expect.poll(async () => (await editor(page).evaluate((el) => [...el.querySelectorAll(".cm-line")].map((l) => l.textContent)))).toEqual([
    "Trip",
    expect.stringMatching(/^!\[garden\]\(attachments\/[0-9a-f]{64}\.png\)$/),
    expect.stringMatching(/^\[Report\.PDF\]\(attachments\/[0-9a-f]{64}\.pdf\)$/),
  ]);

  // A file that is not an image is a box below its line, which opens it as
  // a download, from this device.
  await expect(fileBox(page)).toHaveCount(1);
  await expect(fileBox(page).locator(".cm-file-name")).toHaveText("Report.PDF");
  await expect(fileBox(page).locator(".cm-file-info")).toHaveText("PDF · 1 KB");
  await page.context().setOffline(true);
  let download = page.waitForEvent("download");
  await page.getByRole("button", { name: "Open Report.PDF" }).click();
  expect((await download).suggestedFilename()).toBe("Report.PDF");
  // Ctrl-click on the link opens it too.
  download = page.waitForEvent("download");
  await editor(page).locator(".cm-line").getByText("Report.PDF").click({ modifiers: ["ControlOrMeta"] });
  expect((await download).suggestedFilename()).toBe("Report.PDF");
});

test("a file another device attached opens from the server, and says so when no one has it yet", async ({ page, newDevice }) => {
  await openApp(page);
  await newNote(page, "Tickets\n");
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Attach" }).click();
  await (await chooser).setFiles({ name: "Statements.pdf", mimeType: "application/pdf", buffer: Buffer.from("%PDF-1.4 the programme") });
  await expect(fileBox(page)).toBeVisible();
  await saved(page);
  await pushed(page);

  const other = await newDevice();
  // The server does not have the file at first.
  await other.route("**/attachments/*", (route) => (route.request().method() === "GET" ? route.fulfill({ status: 404, body: "{}" }) : route.fallback()));
  await openApp(other);
  await card(other, "Tickets").click();
  // Until this device has the file, its size is not known.
  await expect(fileBox(other).locator(".cm-file-info")).toHaveText("PDF");
  await other.getByRole("button", { name: "Open Statements.pdf" }).click();
  await expect(fileBox(other).getByRole("alert")).toHaveText("Statements.pdf is not on this device, and the server does not have it yet.");

  await other.unrouteAll();
  const download = other.waitForEvent("download");
  await other.getByRole("button", { name: "Open Statements.pdf" }).click();
  expect((await download).suggestedFilename()).toBe("Statements.pdf");
  await expect(fileBox(other).getByRole("alert")).toBeHidden();
});

test("a file over 16 MB is refused with a message, and nothing is inserted", async ({ page }) => {
  await openApp(page);
  await newNote(page, "Video");
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Attach" }).click();
  await (await chooser).setFiles({ name: "clip.mov", mimeType: "video/quicktime", buffer: Buffer.alloc(16 * 1024 * 1024 + 1) });
  await expect(page.getByRole("alert")).toHaveText("clip.mov is larger than 16 MB, so it was not attached.");
  await expect(editor(page)).toHaveText("Video");
});

test("a note that arrives before its image shows a placeholder, then the image", async ({ page, newDevice }) => {
  await openApp(page);
  await newNote(page, "Arrives first\n");
  await sendFile(page, "paste", png);
  await expect(editor(page)).toContainText("](attachments/");
  await saved(page);
  await pushed(page);

  const other = await newDevice();
  // The image is not on the server for this device yet.
  await other.route("**/attachments/*", (route) => (route.request().method() === "GET" ? route.fulfill({ status: 404, body: "{}" }) : route.fallback()));
  await openApp(other);
  await card(other, "Arrives first").click();
  await expect(placeholder(other)).toHaveText("garden: this image is not on this device yet.");
  await expect(editor(other)).toContainText("Arrives first");

  await other.unrouteAll();
  // Opening the note again asks for it again.
  await other.reload();
  await expect(image(other)).toBeVisible();
  await expect(placeholder(other)).toHaveCount(0);
});

const SVG = `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20"><script>parent.svgRan = true; window.svgRan = true;</script><rect width="40" height="20" fill="teal"/></svg>`;

test("audio, video, SVG and text files are previewed in their box, on every device; a PDF is not", async ({ page, newDevice }) => {
  await openApp(page);
  await newNote(page, "Files\n");
  const csv = Array.from({ length: 10 }, (_, i) => `row ${i + 1},value`).join("\n") + "\n";
  await attach(page, { name: "Data.csv", mimeType: "text/csv", buffer: Buffer.from(csv) });
  await attach(page, { name: "Logo.svg", mimeType: "image/svg+xml", buffer: Buffer.from(SVG) });
  await attach(page, { name: "Memo.m4a", mimeType: "application/octet-stream", buffer: Buffer.from("not really audio") });
  await attach(page, { name: "Clip.webm", mimeType: "video/webm", buffer: Buffer.from("not really video") });
  await attach(page, { name: "Report.pdf", mimeType: "application/pdf", buffer: Buffer.from("%PDF-1.4 a report") });

  // Text: the first lines, then all of them.
  const text = page.getByLabel("Preview of Data.csv");
  await expect(text).toHaveText(Array.from({ length: 8 }, (_, i) => `row ${i + 1},value`).join("\n"));
  await page.getByRole("button", { name: "Show all 10 lines" }).click();
  await expect(text).toContainText("row 10,value");
  await page.getByRole("button", { name: "Show less" }).click();
  await expect(text).not.toContainText("row 10,value");

  // SVG: an image that shows, whose script never runs.
  const svg = page.getByRole("img", { name: "Preview of Logo.svg" });
  await expect.poll(() => svg.evaluate((img) => (img as HTMLImageElement).naturalWidth)).toBe(40);
  expect(await page.evaluate(() => (window as unknown as { svgRan?: boolean }).svgRan)).toBeUndefined();

  // Audio and video: the browser's player, with Open still there.
  await expect(page.locator("audio.cm-file-preview")).toHaveAttribute("aria-label", "Preview of Memo.m4a");
  await expect(page.locator("video.cm-file-preview")).toHaveAttribute("aria-label", "Preview of Clip.webm");
  await expect(page.getByRole("button", { name: "Open Memo.m4a" })).toBeVisible();
  await expect(fileBox(page).filter({ hasText: "Report.pdf" }).locator(".cm-file-preview")).toHaveCount(0);

  await pushed(page);
  const other = await newDevice();
  await openApp(other);
  await card(other, "Files").click();
  await expect(other.getByLabel("Preview of Data.csv")).toContainText("row 1,value");
  await expect(other.getByRole("img", { name: "Preview of Logo.svg" })).toBeVisible();
});
