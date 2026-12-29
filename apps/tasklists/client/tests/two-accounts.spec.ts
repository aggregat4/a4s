import type { BrowserContext, Page } from "@playwright/test";
import { buildExportSnapshot, stringifyExportSnapshot } from "../src/app/export-snapshot.js";
import { test, expect } from "./fixtures";
import { openSidebarOptions } from "./helpers/sidebar";

// Two people using one browser. In dev mode the user is a cookie, so changing it
// is signing in with another account.
async function signInAs(context: BrowserContext, user: string, baseURL: string) {
  await context.addCookies([{ name: "a4_dev_user", value: user, url: baseURL }]);
}

async function addList(page: Page, title: string) {
  await openSidebarOptions(page);
  page.once("dialog", (dialog) => dialog.accept(title));
  await page.getByRole("button", { name: "Add list" }).click();
  await expect(list(page, title)).toBeVisible();
}

function list(page: Page, title: string) {
  return page.locator(".sidebar-list-button", { hasText: title });
}

test("each account in a browser has its own lists", async ({ page, context, baseURL }, testInfo) => {
  const alice = `alice-${testInfo.testId}-${testInfo.repeatEachIndex}`;
  const bob = `bob-${testInfo.testId}-${testInfo.repeatEachIndex}`;

  await signInAs(context, alice, baseURL!);
  await page.goto("/");
  await addList(page, "Alice's list");
  // This list stays in the browser: it cannot be sent before Bob signs in.
  await page.route("**/sync/push", (route) => route.abort());
  await addList(page, "Alice's unsent list");

  // Alice leaves the app before Bob signs in: left open, it would reload by
  // itself once it noticed, in the middle of the test's own navigation.
  await page.goto("about:blank");
  await signInAs(context, bob, baseURL!);
  await page.unroute("**/sync/push");
  await page.goto("/");
  await addList(page, "Bob's list");
  await expect(list(page, "Alice's")).toHaveCount(0);

  await page.goto("about:blank");
  await signInAs(context, alice, baseURL!);
  const sent = page.waitForResponse((r) => r.url().endsWith("/sync/push") && r.ok());
  await page.goto("/");
  await expect(list(page, "Alice's unsent list")).toBeVisible();
  await expect(list(page, "Alice's list")).toBeVisible();
  await expect(list(page, "Bob's list")).toHaveCount(0);
  await sent;
});

test.describe("with a tab left open", () => {
  // Requests that go through the service worker cannot be held back.
  test.use({ serviceWorkers: "block" });

  test("a tab left open moves to the account that signed in", async ({ page, context, baseURL }, testInfo) => {
    const alice = `alice-${testInfo.testId}-${testInfo.repeatEachIndex}`;
    const bob = `bob-${testInfo.testId}-${testInfo.repeatEachIndex}`;

    // Bob replaced his lists with an import before, so the server has a
    // snapshot to hand to a client with other lists.
    await signInAs(context, bob, baseURL!);
    await context.request.post("/sync/reset", {
      data: {
        clientId: "import",
        datasetGenerationKey: crypto.randomUUID(),
        snapshot: stringifyExportSnapshot(
          buildExportSnapshot({ registryState: { clock: 0, entries: [] }, lists: [] })
        ),
      },
    });

    await signInAs(context, alice, baseURL!);
    await page.goto("/");
    await addList(page, "Alice's list");

    // The tab reloads at its first request after Bob signs in, so its requests
    // wait until the list was added.
    let release = () => {};
    const released = new Promise<void>((resolve) => (release = resolve));
    await page.route("**/sync/**", async (route) => {
      await released;
      await route.continue();
    });
    await signInAs(context, bob, baseURL!);
    const reloaded = page.waitForEvent("load");
    await addList(page, "Added in Alice's tab");
    release();
    await reloaded;
    await expect(list(page, "Alice's")).toHaveCount(0);
    await addList(page, "Bob's list");

    await page.goto("about:blank");
    await signInAs(context, alice, baseURL!);
    await page.goto("/");
    await expect(list(page, "Alice's list")).toBeVisible();
    await expect(list(page, "Added in Alice's tab")).toBeVisible();
    await expect(list(page, "Bob's list")).toHaveCount(0);
  });
});
