/**
 * Signing in and out, and a device's notes belonging to one account
 * (notes-spec §5.6, §14).
 */

import { expect, test } from "./fixtures";
import { card, editor, newNote, openApp, pushed, syncNow, typeAtEnd } from "./helpers";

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
