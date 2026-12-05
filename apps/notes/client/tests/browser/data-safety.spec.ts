/**
 * The milestone 1 data safety acceptance tests (notes-spec §14).
 */

import { expect, test, type Page } from "@playwright/test";
import { newNote, card, editor, openApp, typeAtEnd } from "./helpers";

test("an edit the app said was saved is there after closing the page", async ({ context }) => {
  const page = await context.newPage();
  await openApp(page);
  await newNote(page, "Keep this");
  await card(page, "Keep this").click();
  await typeAtEnd(page, "\nevery word");
  // Closed right after the app said "Saved".
  await page.close();

  const reopened = await context.newPage();
  await openApp(reopened);
  await card(reopened, "Keep this").click();
  await expect(editor(reopened)).toContainText("every word");
});

/** Two tabs of one browser with the same note open. */
async function twoTabs(pages: [Page, Page]): Promise<void> {
  const [a, b] = pages;
  await openApp(a);
  await newNote(a, "Shared\nline one\nline two");
  await openApp(b);
  await card(b, "Shared").click();
  await card(a, "Shared").click();
}

test("two tabs editing one note see each other's edits", async ({ context }) => {
  const a = await context.newPage();
  const b = await context.newPage();
  await twoTabs([a, b]);
  await typeAtEnd(a, "\nfrom A");
  await expect(editor(b)).toContainText("from A");
  await typeAtEnd(b, "\nfrom B");
  await expect(editor(a)).toContainText("from B");
});

test("two offline tabs keep both edits, also when their messages are lost", async ({ context }) => {
  // Tabs do not hear from each other: BroadcastChannel delivers nothing.
  await context.addInitScript(() => {
    class Deaf extends EventTarget {
      constructor(readonly name: string) {
        super();
      }
      postMessage(): void {}
      close(): void {}
    }
    Object.defineProperty(window, "BroadcastChannel", { value: Deaf });
  });
  const a = await context.newPage();
  const b = await context.newPage();
  await twoTabs([a, b]);
  await context.setOffline(true);

  // Both tabs edit the note they loaded before the other's edit.
  await editor(a).getByText("line one").click();
  await a.keyboard.press("End");
  await a.keyboard.type(" (A)");
  await editor(b).getByText("line two").click();
  await b.keyboard.press("End");
  await b.keyboard.type(" (B)");
  await expect(a.getByRole("status").filter({ hasText: "Saved" })).toBeVisible();
  await expect(b.getByRole("status").filter({ hasText: "Saved" })).toBeVisible();

  // Without messages, a tab does not know yet what the other saved.
  await expect(editor(a)).not.toContainText("(B)");

  // Returning to a tab merges what the other saved.
  for (const page of [a, b]) {
    await page.evaluate(() => window.dispatchEvent(new Event("focus")));
    await expect(editor(page).locator(".cm-line")).toHaveText(["Shared", "line one (A)", "line two (B)"]);
  }

  // And both edits are stored.
  await context.setOffline(false);
  for (const page of [a, b]) {
    await page.reload();
    await card(page, "Shared").click();
    await expect(editor(page).locator(".cm-line")).toHaveText(["Shared", "line one (A)", "line two (B)"]);
  }
});
