/**
 * Importing an Obsidian vault and exporting all notes (notes-spec §10).
 */

import { cp, mkdir, readFile, writeFile } from "node:fs/promises";
import { dirname, join, resolve } from "node:path";
import { expect, test, type Page } from "./fixtures";
import { attach, card, editor, imageOpens, newNote, openApp, PNG, pushed } from "./helpers";

const VAULT = resolve(__dirname, "fixtures", "vault");

/** Opens a rarely used action, which Settings holds. */
async function fromSettings(page: Page, action: string): Promise<void> {
  await page.getByRole("button", { name: "Settings" }).click();
  await page.getByRole("dialog", { name: "Settings" }).getByRole("button", { name: action }).click();
}

async function chooseVault(page: Page, vault = VAULT): Promise<void> {
  await fromSettings(page, "Import from Obsidian…");
  await expect(page.getByRole("dialog", { name: "Settings" })).toBeHidden();
  await page.getByLabel("Vault folder").setInputFiles(vault);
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
  await expect(dialog.getByText("1 wikilinks in 1 notes stay as text.")).toBeVisible();
  await expect(dialog.getByText("1 embed. 1 image and 0 other files become attachments, 1 KB in all.")).toBeVisible();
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
  // The embedded image is an attachment, shown below its line.
  await expect(editor(page)).toContainText(/!\[diagram\]\(attachments\/[0-9a-f]{64}\.png\)/);
  await imageOpens(page);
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

test("importing again adds the files that notes imported before embed, by an edit that syncs", async ({ page, newDevice }) => {
  // A first import without the attachments folder leaves the embed as text.
  const partial = test.info().outputPath("vault");
  await cp(VAULT, partial, { recursive: true, filter: (from) => !from.includes("Attachments") });
  await openApp(page);
  await chooseVault(page, partial);
  const dialog = page.getByRole("dialog", { name: "Import from Obsidian" });
  await expect(dialog.getByText("Not in the vault, so they stay as text:")).toBeVisible();
  await expect(dialog.getByText("Sysadmin/Hetzner Servers/Backups.md: diagram.png")).toBeVisible();
  await dialog.getByRole("button", { name: "Import 5 notes" }).click();
  await expect(dialog.getByText("Imported 5 of 5 notes.")).toBeVisible();
  await dialog.getByRole("button", { name: "Close" }).click();
  // The note is open, and edited in Notes since.
  await card(page, "Backups").click();
  await editor(page).getByText("restic runs nightly").click();
  await page.keyboard.press("End");
  await page.keyboard.type(" Checked.");
  await expect(page.getByRole("status").filter({ hasText: /^Saved$/ })).toBeVisible();

  // Offline, so only the import itself can update the open note.
  await page.context().setOffline(true);
  await chooseVault(page);
  await expect(dialog.getByText("0 notes to import. 5 imported before and skipped. 1 note imported before gets its embedded files as attachments.")).toBeVisible();
  await dialog.getByRole("button", { name: "Update 1 note" }).click();
  await expect(dialog.getByText("Updated 1 of 1 note.")).toBeVisible();
  await dialog.getByRole("button", { name: "Close" }).click();

  // The open note shows the image, and keeps the edit made in Notes.
  await expect(editor(page)).toContainText("Checked.");
  await expect(editor(page)).not.toContainText("![[diagram.png]]");
  await imageOpens(page);

  // Another device gets the edit and the image.
  await page.context().setOffline(false);
  await pushed(page);
  const other = await newDevice();
  await openApp(other);
  await card(other, "Backups").click();
  await imageOpens(other);

  // A third import finds nothing left to do.
  await chooseVault(page);
  await expect(dialog.getByText("0 notes to import. 5 imported before and skipped.")).toBeVisible();
  await expect(dialog.getByRole("button", { name: "Import 0 notes" })).toBeDisabled();
});

/** The import paths of the notes stored in IndexedDB, one per note. */
function storedImportPaths(page: Page): Promise<string[]> {
  return page.evaluate(
    () =>
      new Promise<string[]>((resolve, reject) => {
        const open = indexedDB.open("a4-notes");
        open.onerror = () => reject(open.error);
        open.onsuccess = () => {
          const all = open.result.transaction("notes").objectStore("notes").getAll();
          all.onsuccess = () => {
            open.result.close();
            resolve((all.result as { metadata: { importedFrom?: { path: string } } | null }[]).map((r) => r.metadata?.importedFrom?.path ?? ""));
          };
        };
      }),
  );
}

/**
 * Holds a write transaction on the notes until released, so the import's
 * next save waits: a test can then stop it at a known point.
 */
async function holdSaves(page: Page): Promise<() => Promise<void>> {
  await page.evaluate(
    () =>
      new Promise<void>((held, reject) => {
        const open = indexedDB.open("a4-notes");
        open.onerror = () => reject(open.error);
        open.onsuccess = () => {
          const db = open.result;
          const store = db.transaction("notes", "readwrite").objectStore("notes");
          const w = window as unknown as { releaseSaves?: () => void };
          let released = false;
          w.releaseSaves = () => (released = true);
          // A transaction lives while it has requests, so keep making one.
          const spin = () => {
            if (released) db.close();
            else store.count().onsuccess = spin;
          };
          spin();
          held();
        };
      }),
  );
  return () => page.evaluate(() => (window as unknown as { releaseSaves: () => void }).releaseSaves());
}

test("an import stopped halfway and run again has every note exactly once", async ({ page }) => {
  await openApp(page);
  await chooseVault(page);
  const dialog = page.getByRole("dialog", { name: "Import from Obsidian" });
  await expect(dialog.getByText("5 notes to import.")).toBeVisible();

  // Stopped while its first note is being saved: that note is kept.
  const release = await holdSaves(page);
  await dialog.getByRole("button", { name: "Import 5 notes" }).click();
  await dialog.getByRole("button", { name: "Stop" }).click();
  await release();
  await expect(dialog.getByText("Imported 1 of 5 notes.")).toBeVisible();
  // The tab is closed and opened again.
  await page.reload();
  expect(await storedImportPaths(page)).toHaveLength(1);

  await chooseVault(page);
  await expect(dialog.getByText("4 notes to import. 1 imported before and skipped.")).toBeVisible();
  await dialog.getByRole("button", { name: "Import 4 notes" }).click();
  await expect(dialog.getByText("Imported 4 of 4 notes.")).toBeVisible();
  const paths = await storedImportPaths(page);
  expect(paths).toHaveLength(5);
  expect(new Set(paths).size).toBe(5);
});

/** The files of a stored zip archive, read from its central directory. */
function unzip(archive: Buffer): Map<string, Buffer> {
  const files = new Map<string, Buffer>();
  const end = archive.length - 22;
  expect(archive.readUInt32LE(end)).toBe(0x06054b50);
  let at = archive.readUInt32LE(end + 16);
  for (let i = archive.readUInt16LE(end + 10); i > 0; i--) {
    const size = archive.readUInt32LE(at + 20);
    const nameLength = archive.readUInt16LE(at + 28);
    const local = archive.readUInt32LE(at + 42);
    const name = archive.toString("utf8", at + 46, at + 46 + nameLength);
    const data = local + 30 + archive.readUInt16LE(local + 26) + archive.readUInt16LE(local + 28);
    files.set(name, archive.subarray(data, data + size));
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
  await fromSettings(page, "Export all notes");
  const download = await downloading;
  expect(download.suggestedFilename()).toBe("notes-2026-11-25.zip");
  const files = unzip(await readFile((await download.path())!));
  expect([...files.keys()].sort()).toEqual(["Garden plans.md", "Größe 42.md"]);
  expect(files.get("Garden plans.md")?.toString()).toBe(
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

test("an export imported into another account keeps its images and files, which open", async ({ page, browser, baseURL, userCookie }) => {
  await openApp(page);
  await newNote(page, "Garden plans\n");
  await attach(page, { name: "rose.png", mimeType: "image/png", buffer: PNG });
  const pdf = Buffer.from("%PDF-1.4 the plan");
  await attach(page, { name: "Plan.pdf", mimeType: "application/pdf", buffer: pdf });
  await imageOpens(page);
  const lines = await editor(page).evaluate((el) => [...el.querySelectorAll(".cm-line")].map((l) => l.textContent ?? ""));

  const downloading = page.waitForEvent("download");
  await fromSettings(page, "Export all notes");
  const files = unzip(await readFile((await (await downloading).path())!));
  expect([...files.keys()].sort()).toEqual([
    "Garden plans.md",
    expect.stringMatching(/^attachments\/[0-9a-f]{64}\.pdf$/),
    expect.stringMatching(/^attachments\/[0-9a-f]{64}\.png$/),
  ]);
  const folder = test.info().outputPath("export");
  for (const [path, data] of files) {
    await mkdir(dirname(join(folder, path)), { recursive: true });
    await writeFile(join(folder, path), data);
  }

  // Another account imports the export.
  const context = await browser.newContext({ baseURL, storageState: { cookies: [{ ...userCookie, value: `${userCookie.value}-other` }], origins: [] } });
  const other = await context.newPage();
  await openApp(other);
  await chooseVault(other, folder);
  const dialog = other.getByRole("dialog", { name: "Import from Obsidian" });
  await expect(dialog.getByText("1 image and 1 other file become attachments")).toBeVisible();
  await dialog.getByRole("button", { name: "Import 1 note" }).click();
  await expect(dialog.getByText("Imported 1 of 1 note.")).toBeVisible();
  await dialog.getByRole("button", { name: "Close" }).click();

  // The note refers to its files as it did, and they open.
  await card(other, "Garden plans").click();
  await imageOpens(other);
  for (const line of lines) await expect(editor(other)).toContainText(line);
  await context.setOffline(true);
  await editor(other).getByText("Plan.pdf").click();
  const opened = other.waitForEvent("download");
  await other.getByRole("button", { name: "Open Plan.pdf" }).click();
  expect(await readFile((await (await opened).path())!)).toEqual(pdf);
  await context.close();
});

test("the export lists the attachments neither the device nor the server has", async ({ page }) => {
  await openApp(page);
  const lost = "0".repeat(64);
  await newNote(page, `Trip\n![map](attachments/${lost}.png)`);
  const downloading = page.waitForEvent("download");
  await fromSettings(page, "Export all notes");
  const files = unzip(await readFile((await (await downloading).path())!));
  expect([...files.keys()]).toEqual(["Trip.md"]);
  await expect(page.getByRole("dialog", { name: "Settings" }).getByText(`Trip.md: attachments/${lost}.png`)).toBeVisible();
});
