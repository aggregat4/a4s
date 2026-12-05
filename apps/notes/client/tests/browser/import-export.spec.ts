/**
 * Exporting all notes (notes-spec §10).
 */

import { readFile } from "node:fs/promises";
import { expect, test } from "@playwright/test";
import { newNote, openApp } from "./helpers";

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
