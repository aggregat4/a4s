/**
 * Importing an Obsidian vault and exporting all notes (notes-spec §10).
 */

import { readFile } from "node:fs/promises";
import { resolve } from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { card, editor, newNote, openApp } from "./helpers";

const VAULT = resolve(__dirname, "fixtures", "vault");

async function chooseVault(page: Page): Promise<void> {
  await page.getByRole("button", { name: "Import from Obsidian…" }).click();
  await page.getByLabel("Vault folder").setInputFiles(VAULT);
}

test("a vault is imported after its report is checked, and importing again skips what came in", async ({ page }) => {
  await openApp(page);
  await chooseVault(page);
  const dialog = page.getByRole("dialog", { name: "Import from Obsidian" });

  // The report, before anything is saved.
  await expect(dialog.getByText("5 notes to import.")).toBeVisible();
  const folders = dialog.getByRole("table").first();
  await expect(folders.getByRole("row", { name: /Sysadmin\/Hetzner Servers/ })).toContainText("#sysadmin/hetzner-servers");
  await expect(folders.getByRole("row", { name: /_INBOX/ })).toContainText("Inbox");
  await expect(folders.getByRole("row", { name: /\.obsidian/ })).toHaveCount(0);
  await expect(dialog.getByText("2 from front matter")).toBeVisible();
  await expect(dialog.getByText("1 from the file name")).toBeVisible();
  await expect(dialog.getByText(/1 wikilinks in 1 notes stay as text\. 1 embedded files/)).toBeVisible();
  await expect(page.locator(".note-card")).toHaveCount(0);

  // Choices: leave a folder out, keep a field as text.
  await dialog.getByRole("checkbox", { name: "Import Private" }).uncheck();
  await expect(dialog.getByText("4 notes to import.")).toBeVisible();
  await dialog.getByRole("combobox", { name: "Import mood as" }).selectOption("Keep as text");

  await dialog.getByRole("button", { name: "Import 4 notes" }).click();
  await expect(dialog.getByText("Imported 4 of 4 notes.")).toBeVisible();
  await dialog.getByRole("button", { name: "Close" }).click();

  await expect(page.locator(".note-card")).toHaveCount(4);
  await card(page, "Backups").click();
  await expect(editor(page)).toContainText("mood: calm");
  await expect(editor(page)).toContainText("#sysadmin/hetzner-servers");
  const meta = page.locator(".note-meta");
  await expect(meta).toContainText(/Created\s*Mon,? 10 May 2021,? 17:32/);
  await expect(meta).toContainText("Sysadmin/Hetzner Servers/Backups.md");
  await card(page, "Tomato Soup").click();
  await expect(page.getByRole("list", { name: "Tags" }).locator(".tag-link")).toHaveText(["#vegan", "#recipes", "#cooking"]);

  // The inbox folder's note and the one at the top are untagged.
  await page.getByRole("button", { name: /^Inbox/ }).first().click();
  await expect(page.locator(".note-card")).toHaveCount(2);
  await expect(card(page, "Quick idea")).toBeVisible();
  await expect(card(page, "2021-12-10 Meeting")).toBeVisible();

  // Importing again brings in only what was left out.
  await chooseVault(page);
  await expect(dialog.getByText("1 note to import. 4 imported before and skipped.")).toBeVisible();
  await dialog.getByRole("button", { name: "Import 1 note" }).click();
  await expect(dialog.getByText("Imported 1 of 1 note.")).toBeVisible();
  await dialog.getByRole("button", { name: "Close" }).click();
  await page.getByRole("button", { name: /^All notes/ }).first().click();
  await expect(page.locator(".note-card")).toHaveCount(5);
});

/** The files of a stored zip archive, read from its central directory. */
function unzip(archive: Buffer): Map<string, string> {
  const files = new Map<string, string>();
  const end = archive.length - 22;
  expect(archive.readUInt32LE(end)).toBe(0x06054b50);
  let at = archive.readUInt32LE(end + 16);
  for (let i = archive.readUInt16LE(end + 10); i > 0; i--) {
    const size = archive.readUInt32LE(at + 20);
    const nameLength = archive.readUInt16LE(at + 28);
    const local = archive.readUInt32LE(at + 42);
    const name = archive.toString("utf8", at + 46, at + 46 + nameLength);
    const data = local + 30 + archive.readUInt16LE(local + 26) + archive.readUInt16LE(local + 28);
    files.set(name, archive.toString("utf8", data, data + size));
    at += 46 + nameLength + archive.readUInt16LE(at + 30) + archive.readUInt16LE(at + 32);
  }
  return files;
}

test("all notes are exported as Markdown files with front matter in a zip", async ({ page }) => {
  await page.clock.setFixedTime(new Date("2026-11-25T09:14:00+01:00"));
  await openApp(page);
  await newNote(page, "Garden plans\nTomatoes by the wall #house/garden");
  await newNote(page, "Größe: 42?");

  const downloading = page.waitForEvent("download");
  await page.getByRole("button", { name: "Export all notes" }).click();
  const download = await downloading;
  expect(download.suggestedFilename()).toBe("notes-2026-11-25.zip");
  const files = unzip(await readFile((await download.path())!));
  expect([...files.keys()].sort()).toEqual(["Garden plans.md", "Größe 42.md"]);
  expect(files.get("Garden plans.md")).toBe(
    [
      "---",
      "created: 2026-11-25T09:14:00+01:00",
      "timeZone: Europe/Brussels",
      "device: desktop",
      "tags:",
      "  - house/garden",
      "---",
      "Garden plans",
      "Tomatoes by the wall #house/garden",
      "",
    ].join("\n"),
  );
});
