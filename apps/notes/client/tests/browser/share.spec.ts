/**
 * Sharing from iPhone and iPad (notes-spec §8, §12): a share token made in
 * Settings lets the iOS Shortcut send what is shared to the server, which
 * makes it a note every device pulls.
 */

import { request } from "@playwright/test";
import { expect, test } from "./fixtures";
import { card, imageOpens, openApp, PNG, syncNow } from "./helpers";

test("the Shortcut's share, with a token from Settings, becomes a note in the Inbox until the token is revoked", async ({ page, baseURL }) => {
  await openApp(page);
  await page.getByRole("button", { name: "Settings" }).click();
  const settings = page.getByRole("dialog", { name: "Settings" });
  const sharing = settings.getByRole("region", { name: "Sharing from iPhone and iPad" });
  await sharing.getByLabel("Device").fill("iPhone");
  await expect(sharing.getByLabel("Time zone")).toHaveValue("Europe/Brussels");
  await sharing.getByRole("button", { name: "Make a share token" }).click();
  const token = await sharing.getByRole("textbox", { name: "Share token" }).inputValue();
  expect(token).toMatch(/^a4n_/);
  await expect(sharing).toContainText(`${baseURL}/api/share`);
  await expect(sharing).toContainText(`Bearer ${token}`);
  // The steps use the names of iOS 26's Shortcuts app.
  await expect(sharing.locator(".share-made")).toContainText("Show Content");
  await settings.getByRole("button", { name: "Close" }).click();

  // The Shortcut is not the browser: the token is its only credential.
  const shortcut = await request.newContext({ baseURL });
  const share = () =>
    shortcut.post("/api/share", {
      headers: { Authorization: `Bearer ${token}` },
      multipart: {
        comment: "For the trip",
        text: "Tide table",
        files: { name: "IMG_1.png", mimeType: "image/png", buffer: PNG },
      },
    });
  const saved = await share();
  expect(saved.status()).toBe(201);
  expect(await saved.text()).toBe("Saved to Notes.");

  await syncNow(page);
  const inbox = page.getByRole("navigation", { name: "Notes" }).getByRole("button", { name: /^Inbox/ });
  await expect(inbox).toContainText("1");
  await card(page, "For the trip").click();
  await expect(page.locator(".note-editor .cm-content")).toContainText("Tide table");
  await imageOpens(page);
  await expect(page.locator(".note-meta")).toContainText("Shared from another app");
  await expect(page.locator(".note-meta")).toContainText("iPhone");

  // The token is shown once; revoking it stops the Shortcut.
  await page.getByRole("button", { name: "Settings" }).click();
  await expect(sharing.getByRole("textbox", { name: "Share token" })).toHaveCount(0);
  await expect(sharing.getByRole("list", { name: "Share tokens" })).toContainText(/iPhone\s+Europe\/Brussels · made .* · last used /);
  await sharing.getByRole("button", { name: "Revoke iPhone's share token" }).click();
  await expect(sharing.getByRole("list", { name: "Share tokens" })).toHaveCount(0);
  const refused = await share();
  expect(refused.status()).toBe(401);
  expect(await refused.text()).toContain("Settings");
  await shortcut.dispose();
});

test("signed out, Settings does not offer sharing from iPhone and iPad", async ({ newDevice }) => {
  const page = await newDevice({ signedIn: false });
  await openApp(page);
  await page.getByRole("button", { name: "Settings" }).click();
  await expect(page.getByRole("dialog", { name: "Settings" })).toBeVisible();
  await expect(page.getByRole("region", { name: "Sharing from iPhone and iPad" })).toHaveCount(0);
});
