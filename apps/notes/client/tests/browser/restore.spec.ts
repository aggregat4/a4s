/**
 * Recovery after the server is restored from a backup (notes-spec §5.8,
 * the milestone 2 acceptance tests in §14). The dev-mode server simulates
 * a restore for the test's own user.
 */

import { expect, test, type Page } from "./fixtures";
import { card, editor, newNote, openApp, pushed, storedMeta, syncNow, typeAtEnd } from "./helpers";

/** The server's latest sequence for the signed-in user. */
function latest(page: Page): Promise<number> {
  return page.evaluate(async () => ((await (await fetch("/sync/pull?since=0")).json()) as { latest: number }).latest);
}

/** Restores the user's data from a backup taken at server sequence `keep`. */
async function restore(page: Page, keep: number): Promise<void> {
  const status = await page.evaluate(async (keep) => (await fetch(`/dev/restore?keep=${keep}`, { method: "POST" })).status, keep);
  expect(status).toBe(204);
}

/** Waits until the device has recovered and synced in the server's new generation. */
async function recovered(page: Page, oldGeneration: string): Promise<void> {
  await expect.poll(async () => ((await storedMeta(page, "syncCursor")) as { generation: string } | undefined)?.generation).not.toBe(oldGeneration);
}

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
