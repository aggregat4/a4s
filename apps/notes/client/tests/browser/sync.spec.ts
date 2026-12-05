/**
 * Sync between devices and tabs (notes-spec §5, §14). Each device is a
 * browser of its own, signed in as the test's user.
 */

import { expect, test } from "./fixtures";
import { card, editor, newNote, openApp, pushed, syncNow, typeAtEnd } from "./helpers";

test("two devices editing the same note offline converge once they are back online", async ({ newDevice }) => {
  const a = await newDevice();
  await openApp(a);
  await newNote(a, "Shared\nline one");
  await pushed(a);
  const b = await newDevice();
  await openApp(b);
  for (const page of [a, b]) {
    await card(page, "Shared").click();
    await page.context().setOffline(true);
  }
  await typeAtEnd(a, "\nfrom A");
  await typeAtEnd(b, "\nfrom B");
  await expect(a.getByRole("status").filter({ hasText: "Offline. Changes are saved on this device." })).toBeVisible();

  for (const page of [a, b]) await page.context().setOffline(false);
  await pushed(a);
  await pushed(b);
  for (const page of [a, b]) {
    await syncNow(page);
    await expect(editor(page)).toContainText("from A");
    await expect(editor(page)).toContainText("from B");
  }
  expect(await editor(a).innerText()).toBe(await editor(b).innerText());
});

test("two tabs and another device see each other's edits", async ({ page: tabA, context, newDevice }) => {
  const tabB = await context.newPage();
  await openApp(tabA);
  await newNote(tabA, "Tabs\nstart");
  await openApp(tabB);
  await card(tabB, "Tabs").click();
  await card(tabA, "Tabs").click();
  await typeAtEnd(tabA, "\nfrom tab A");
  await typeAtEnd(tabB, "\nfrom tab B");
  // The tabs share one outbox.
  await pushed(tabA);

  const other = await newDevice();
  await openApp(other);
  await card(other, "Tabs").click();
  await expect(editor(other)).toContainText("from tab A");
  await expect(editor(other)).toContainText("from tab B");

  await typeAtEnd(other, "\nfrom the other device");
  await pushed(other);
  // One tab pulls; the other hears of it from that tab.
  await syncNow(tabA);
  await expect(editor(tabA)).toContainText("from the other device");
  await expect(editor(tabB)).toContainText("from the other device");
});

test("another device's edits pushed between this device's pull and push are not skipped", async ({ newDevice }) => {
  const a = await newDevice();
  await openApp(a);
  await newNote(a, "Race\nstart");
  await pushed(a);
  const b = await newDevice();
  await openApp(b);
  await card(b, "Race").click();
  await card(a, "Race").click();

  // After A's last pull, B pushes; then A pushes, which makes the server's
  // latest sequence pass B's edit before A has pulled it.
  await typeAtEnd(b, "\nfrom B");
  await pushed(b);
  await typeAtEnd(a, "\nfrom A");
  await pushed(a);
  await expect(editor(a)).toContainText("from B");
  await a.reload();
  await card(a, "Race").click();
  await expect(editor(a)).toContainText("from B");
});

test("a device keeps the notes it made before its first sync and gets the account's notes", async ({ newDevice, userCookie }) => {
  const a = await newDevice();
  await openApp(a);
  await newNote(a, "From A");
  await pushed(a);

  const b = await newDevice({ signedIn: false });
  await openApp(b);
  await newNote(b, "From B before signing in");
  await expect(b.getByRole("status").filter({ hasText: "Sign in to sync" })).toBeVisible();

  await b.context().addCookies([userCookie]);
  await syncNow(b);
  await expect(card(b, "From A")).toBeVisible();
  await expect(card(b, "From B before signing in")).toBeVisible();
  await expect(b.getByRole("status").filter({ hasText: "Sign in to sync" })).toBeHidden();
  await pushed(b);
  await syncNow(a);
  await expect(card(a, "From B before signing in")).toBeVisible();
});
