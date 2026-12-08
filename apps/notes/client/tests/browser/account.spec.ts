/**
 * Signing in and out, and a device's notes belonging to one account
 * (notes-spec §5.6, §14).
 */

import { expect, test } from "./fixtures";
import { card, editor, newNote, openApp, outboxCount, pushed, syncNow, typeAtEnd } from "./helpers";

test("edits made while the session has expired sync once signed in again", async ({ page, context, userCookie, newDevice }) => {
  await openApp(page);
  await newNote(page, "Expiring\nstart");
  await pushed(page);

  await context.clearCookies();
  await card(page, "Expiring").click();
  await typeAtEnd(page, "\nwhile signed out");
  await syncNow(page);
  const signIn = page.getByRole("link", { name: "Sign in to sync" });
  await expect(signIn).toBeVisible();

  // The server's sign-in ends back in the app.
  await context.addCookies([userCookie]);
  await signIn.click();
  await expect(signIn).toBeHidden();
  await pushed(page);
  const other = await newDevice();
  await openApp(other);
  await card(other, "Expiring").click();
  await expect(editor(other)).toContainText("while signed out");
});

test("signing in as another account after the session expired pushes nothing to it", async ({ page, context, userCookie, newDevice }) => {
  const otherCookie = { ...userCookie, value: `${userCookie.value}-other` };
  await openApp(page);
  await newNote(page, "Mine\nstart");
  await pushed(page);
  await context.clearCookies();
  await card(page, "Mine").click();
  await typeAtEnd(page, "\nnot for the other account");

  await context.addCookies([otherCookie]);
  await syncNow(page);
  const status = page.getByRole("status").filter({ hasText: "so nothing is synced" });
  await expect(status).toContainText(`belong to ${userCookie.value}, and you are signed in as ${otherCookie.value}`);
  const otherDevice = await newDevice({ signedIn: false });
  await otherDevice.context().addCookies([otherCookie]);
  await openApp(otherDevice);
  await expect(otherDevice.locator(".list-count")).toHaveText("0 notes");

  await expect(status.getByRole("button", { name: `Sign in as ${userCookie.value}` })).toBeVisible();
  expect(await outboxCount(page)).toBeGreaterThan(0);

  // Signed in with the notes' account again, the waiting edit is pushed.
  await context.clearCookies();
  await context.addCookies([userCookie]);
  await syncNow(page);
  await expect(card(page, "Mine")).toBeVisible();
  await pushed(page);
  const mine = await newDevice();
  await openApp(mine);
  await card(mine, "Mine").click();
  await expect(editor(mine)).toContainText("not for the other account");
});

test("settings show the account and the last sync, and signing out keeps the notes", async ({ page, userCookie }) => {
  await openApp(page);
  await newNote(page, "Settled");
  await pushed(page);
  await page.getByRole("button", { name: "Settings" }).first().click();
  const settings = page.getByRole("dialog", { name: "Settings" });
  const setting = (name: string) => settings.locator("div", { has: page.locator("dt", { hasText: name }) }).locator("dd");
  await expect(setting("Signed in as")).toHaveText(userCookie.value);
  await expect(setting("Notes on this device belong to")).toHaveText(userCookie.value);
  await expect(setting("Last synced")).not.toHaveText("Never");
  await expect(setting("Waiting to sync")).toHaveText("Nothing");

  await settings.getByRole("button", { name: "Sign out" }).click();
  await expect(setting("Signed in as")).toHaveText("Not signed in");
  await expect(settings.getByRole("button", { name: "Sign in" })).toBeVisible();
  await settings.getByRole("button", { name: "Close" }).click();
  await expect(page.getByRole("link", { name: "Sign in to sync" })).toBeVisible();
  await expect(card(page, "Settled")).toBeVisible();
});

test("Settings says which release the app on this device and the server are", async ({ page }) => {
  await page.route("/version", (route) => route.fulfill({ json: { version: "v9.8.7" } }));
  await openApp(page);
  await page.getByRole("button", { name: "Settings" }).click();
  const settings = page.getByRole("dialog", { name: "Settings" });
  // A build that is not a release says so.
  await expect(settings.locator("dt", { hasText: "App version" }).locator("+ dd")).toHaveText("dev");
  await expect(settings.locator("dt", { hasText: "Server version" }).locator("+ dd")).toHaveText("v9.8.7");
  await settings.getByRole("button", { name: "Close" }).click();

  // Offline, the server cannot say.
  await page.unroute("/version");
  await page.route("/version", (route) => route.abort());
  await page.getByRole("button", { name: "Settings" }).click();
  await expect(settings.locator("dt", { hasText: "Server version" }).locator("+ dd")).toHaveText("Not known while offline.");
});
