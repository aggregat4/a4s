/**
 * Recovery after the server is restored from a backup (notes-spec §5.8,
 * the milestone 2 and 3 acceptance tests in §14). The dev-mode server simulates
 * a restore for the test's own user.
 */

import { expect, test } from "./fixtures";
import {
  attach,
  card,
  editor,
  imageOpens,
  latest,
  newNote,
  openApp,
  PNG,
  pushed,
  recovered,
  restore,
  storedMeta,
  syncNow,
  typeAtEnd,
} from "./helpers";

test("edits the server acknowledged and then lost in a restore come back from a device that has them", async ({ newDevice }) => {
  const a = await newDevice();
  await openApp(a);
  await newNote(a, "Backup\nbefore");
  await pushed(a);
  const backup = await latest(a);
  await card(a, "Backup").click();
  await typeAtEnd(a, "\nacknowledged");
  await pushed(a);

  const b = await newDevice();
  await openApp(b);
  await card(b, "Backup").click();
  await expect(editor(b)).toContainText("acknowledged");
  const { generation } = (await storedMeta(b, "syncCursor")) as { generation: string };

  // The device that made the edit is gone; the server forgets the edit.
  await a.context().close();
  await restore(b, backup);
  // The other device's cursor is now past the server's latest sequence, in
  // another generation: it recovers instead of pulling.
  await typeAtEnd(b, "\nafter the restore");
  await recovered(b, generation);
  await pushed(b);

  const c = await newDevice();
  await openApp(c);
  await card(c, "Backup").click();
  await expect(editor(c)).toContainText("acknowledged");
  await expect(editor(c)).toContainText("after the restore");
});

test("an interrupted recovery completes when it runs again", async ({ page, newDevice }) => {
  await openApp(page);
  await newNote(page, "One");
  await newNote(page, "Two");
  await pushed(page);
  const { generation } = (await storedMeta(page, "syncCursor")) as { generation: string };
  await restore(page, 0);

  // The batch of note states fails; the registry's went through.
  let calls = 0;
  await page.route("**/sync/recover", (route) => (++calls === 2 ? route.abort() : route.continue()));
  await syncNow(page);
  await expect(page.getByRole("status").filter({ hasText: "Can't reach the server" })).toBeVisible();
  expect(((await storedMeta(page, "syncCursor")) as { generation: string }).generation).toBe(generation);

  await syncNow(page);
  await recovered(page, generation);
  await pushed(page);
  const other = await newDevice();
  await openApp(other);
  await expect(card(other, "One")).toBeVisible();
  await expect(card(other, "Two")).toBeVisible();
});

test("an image a restore lost comes back from a device that has it, and opens on another device", async ({ page, newDevice }) => {
  await openApp(page);
  const backup = await latest(page);
  await newNote(page, "Garden plans\n");
  await attach(page, { name: "rose.png", mimeType: "image/png", buffer: PNG });
  await pushed(page);
  const hash = /attachments\/([0-9a-f]{64})\.png/.exec((await editor(page).textContent()) ?? "")![1];
  const { generation } = (await storedMeta(page, "syncCursor")) as { generation: string };

  // The backup is older than the note and its image.
  await restore(page, backup);
  expect(await page.evaluate(async (hash) => (await fetch(`/attachments/${hash}`)).status, hash)).toBe(404);

  await syncNow(page);
  await recovered(page, generation);
  await pushed(page);
  const other = await newDevice();
  await openApp(other);
  await card(other, "Garden plans").click();
  await imageOpens(other);
});
