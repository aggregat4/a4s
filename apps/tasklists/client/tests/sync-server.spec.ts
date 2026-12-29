import type { BrowserContext, Page } from "@playwright/test";
import {
  buildExportSnapshot,
  stringifyExportSnapshot,
} from "../src/app/export-snapshot.js";
import { test, expect } from "./fixtures";
import { dragHandleToTarget } from "./helpers/drag";
import { openSidebarOptions } from "./helpers/sidebar";

const listItemsSelector =
  "[data-role='lists-container'] .list-section.is-visible ol.tasklist li:not(.placeholder):not([hidden])";

function buildEmptySnapshotPayload() {
  return stringifyExportSnapshot(
    buildExportSnapshot({
      registryState: { clock: 0, entries: [] },
      lists: [],
    })
  );
}

async function createList(page: Page, title: string) {
  page.once("dialog", async (dialog) => {
    await dialog.accept(title);
  });
  await openSidebarOptions(page);
  await page.getByRole("button", { name: "Add list" }).click();
  const listButton = page
    .locator("[data-role='sidebar-list'] .sidebar-list-button")
    .filter({ hasText: title })
    .first();
  await expect(listButton).toBeVisible({ timeout: 10_000 });
  await listButton.click();
  await expect(page.locator("[data-role='active-list-title']")).toHaveText(
    title
  );
}

async function selectList(page: Page, title: string) {
  const listButton = page
    .locator("[data-role='sidebar-list'] .sidebar-list-button")
    .filter({ hasText: title })
    .first();
  await expect(listButton).toBeVisible({ timeout: 10_000 });
  await listButton.click();
  await expect(page.locator("[data-role='active-list-title']")).toHaveText(
    title
  );
}

async function addTask(page: Page, text: string) {
  await page.getByRole("button", { name: "Add task" }).click();
  const editor = page
    .locator(listItemsSelector)
    .locator(".text[contenteditable='true']")
    .first();
  await expect(editor).toBeVisible({ timeout: 10_000 });
  await editor.fill(text);
  await page.keyboard.press("Escape");
  await expect(taskItem(page, text)).toBeVisible({ timeout: 10_000 });
}

async function setShowDone(page: Page, value: boolean) {
  const toggle = page.locator(".tasklist-show-done-toggle");
  await expect(toggle).toBeVisible();
  if (value) {
    await toggle.check();
  } else {
    await toggle.uncheck();
  }
  await expect(toggle).toBeChecked({ checked: value });
}

function taskItem(page: Page, text: string) {
  return page.locator(listItemsSelector).filter({ hasText: text }).first();
}

async function completeTask(page: Page, text: string) {
  const item = taskItem(page, text);
  await expect(item).toBeVisible({ timeout: 10_000 });
  await item.locator("input.done-toggle").check();
  await expect(item).toHaveAttribute("data-done", "true");
}

async function deleteTask(page: Page, text: string) {
  const item = taskItem(page, text);
  await expect(item).toBeVisible({ timeout: 10_000 });
  await item.locator(".task-item-toggle").click();
  const deleteButton = item.locator(".task-item-actions button", {
    hasText: "Delete",
  });
  await expect(deleteButton).toBeVisible();
  page.once("dialog", async (dialog) => {
    await dialog.accept();
  });
  await deleteButton.click();
  await expect(taskItem(page, text)).toHaveCount(0);
}

/** The actor id of the app session in `page`. */
async function actorOf(page: Page): Promise<string> {
  await page.waitForFunction(() => Boolean((window as any).listsApp?.repository));
  return page.evaluate(() => (window as any).listsApp.repository.actorId);
}

// Half of all actor ids sort before this one and half after it.
const middleActor = "actor-8";

/**
 * Opens the app in a new tab of `context` whose actor id sorts before
 * `middleActor`, or after it. Every page load is a client with an actor id of
 * its own, drawn at random, so half the tabs opened do; `prepare` runs on
 * each before it loads.
 */
async function openTabWithActor(
  context: BrowserContext,
  half: "earlier" | "later",
  prepare: (page: Page) => Promise<void> = async () => {}
) {
  for (let attempt = 0; attempt < 30; attempt += 1) {
    const page = await context.newPage();
    await prepare(page);
    await page.goto("/?sync=1");
    const actor = await actorOf(page);
    if ((actor < middleActor) === (half === "earlier")) {
      await page.waitForFunction(() => (window as any).listsApp.repository.isSyncEnabled());
      return page;
    }
    await page.close();
  }
  throw new Error(`no tab got an ${half} actor id`);
}

test.beforeEach(async ({ request }) => {
  const response = await request.post("/sync/reset", {
    data: {
      clientId: `e2e-${crypto.randomUUID()}`,
      datasetGenerationKey: crypto.randomUUID(),
      snapshot: buildEmptySnapshotPayload(),
    },
  });
  expect(response.ok()).toBe(true);
});

test("interleaved clients converge after completing and deleting tasks", async ({
  browser,
}) => {
  const contextA = await browser.newContext();
  const contextB = await browser.newContext();
  const pageA = await contextA.newPage();
  const pageB = await contextB.newPage();
  try {
    await Promise.all([
      pageA.waitForResponse((response) =>
        response.url().includes("/sync/bootstrap")
      ),
      pageA.goto("/"),
    ]);
    await Promise.all([
      pageB.waitForResponse((response) =>
        response.url().includes("/sync/bootstrap")
      ),
      pageB.goto("/"),
    ]);

    const listTitle = `Interleaved ${Date.now()}`;
    const alpha = `Alpha ${crypto.randomUUID()}`;
    const beta = `Beta ${crypto.randomUUID()}`;
    const gamma = `Gamma ${crypto.randomUUID()}`;

    await createList(pageA, listTitle);
    await selectList(pageB, listTitle);
    await setShowDone(pageA, true);
    await setShowDone(pageB, true);

    await addTask(pageA, alpha);
    await expect(taskItem(pageB, alpha)).toBeVisible({ timeout: 10_000 });

    await addTask(pageB, beta);
    await expect(taskItem(pageA, beta)).toBeVisible({ timeout: 10_000 });

    await completeTask(pageA, alpha);
    await expect(taskItem(pageB, alpha)).toHaveAttribute("data-done", "true", {
      timeout: 10_000,
    });

    await completeTask(pageB, beta);
    await expect(taskItem(pageA, beta)).toHaveAttribute("data-done", "true", {
      timeout: 10_000,
    });

    await deleteTask(pageA, alpha);
    await expect(taskItem(pageB, alpha)).toHaveCount(0, { timeout: 10_000 });
    await expect(taskItem(pageB, beta)).toHaveAttribute("data-done", "true");

    await deleteTask(pageB, beta);
    await expect(taskItem(pageA, beta)).toHaveCount(0, { timeout: 10_000 });
    await expect(taskItem(pageA, alpha)).toHaveCount(0);

    await addTask(pageA, gamma);
    await expect(taskItem(pageB, gamma)).toBeVisible({ timeout: 10_000 });
    await expect(taskItem(pageB, alpha)).toHaveCount(0);
    await expect(taskItem(pageB, beta)).toHaveCount(0);
  } finally {
    await contextA.close();
    await contextB.close();
  }
});

test("sync propagates tasks between clients", async ({ browser }) => {
  const contextA = await browser.newContext();
  const contextB = await browser.newContext();
  const pageA = await contextA.newPage();
  const pageB = await contextB.newPage();
  try {
    await Promise.all([
      pageA.waitForResponse((response) =>
        response.url().includes("/sync/bootstrap")
      ),
      pageA.goto("/"),
    ]);
    await Promise.all([
      pageB.waitForResponse((response) =>
        response.url().includes("/sync/bootstrap")
      ),
      pageB.goto("/"),
    ]);
    await createList(pageA, "Sync List");
    await selectList(pageB, "Sync List");

    const uniqueText = `Sync task ${Date.now()}`;
    const pushPromise = pageA.waitForResponse(
      (response) =>
        response.url().includes("/sync/push") &&
        response.status() === 200 &&
        (response.request().postData() ?? "").includes(uniqueText),
      { timeout: 10_000 }
    );
    await addTask(pageA, uniqueText);
    await pushPromise;

    const remoteTask = pageB.locator(listItemsSelector).locator(".text", {
      hasText: uniqueText,
    });
    await expect(remoteTask).toHaveCount(1, { timeout: 10_000 });
  } finally {
    await contextA.close();
    await contextB.close();
  }
});

test("late client bootstraps from existing data", async ({ browser }) => {
  const contextA = await browser.newContext();
  const pageA = await contextA.newPage();
  try {
    await Promise.all([
      pageA.waitForResponse((response) =>
        response.url().includes("/sync/bootstrap")
      ),
      pageA.goto("/?sync=1&resetStorage=1"),
    ]);
    await createList(pageA, "Bootstrap List");

    const uniqueText = `Bootstrap task ${Date.now()}`;
    const pushPromise = pageA.waitForResponse(
      (response) =>
        response.url().includes("/sync/push") &&
        response.status() === 200 &&
        (response.request().postData() ?? "").includes(uniqueText),
      { timeout: 10_000 }
    );
    await addTask(pageA, uniqueText);
    await pushPromise;

    const contextB = await browser.newContext();
    const pageB = await contextB.newPage();
    try {
      await Promise.all([
        pageB.waitForResponse((response) =>
          response.url().includes("/sync/bootstrap")
        ),
        pageB.goto("/?sync=1&resetStorage=1"),
      ]);
      await selectList(pageB, "Bootstrap List");
      const remoteTask = pageB.locator(listItemsSelector).locator(".text", {
        hasText: uniqueText,
      });
      await expect(remoteTask).toHaveCount(1, { timeout: 10_000 });
    } finally {
      await contextB.close();
    }
  } finally {
    await contextA.close();
  }
});

test("new tasks go to the top of tasks added by an earlier actor", async ({
  browser,
}) => {
  const contextA = await browser.newContext();
  const contextB = await browser.newContext();
  try {
    const pageA = await openTabWithActor(contextA, "earlier");

    const listTitle = `Prepended ${Date.now()}`;
    await createList(pageA, listTitle);

    // Add enough tasks at the top that the first position reaches digit zero.
    for (let i = 1; i <= 12; i += 1) {
      await addTask(pageA, `Existing ${i}`);
    }

    const pageB = await openTabWithActor(contextB, "later");
    await selectList(pageB, listTitle);
    await expect(taskItem(pageB, "Existing 1")).toBeVisible({
      timeout: 10_000,
    });
    await addTask(pageB, "Newest task");

    await expect(
      pageB.locator(listItemsSelector).locator(".text").first()
    ).toHaveText("Newest task");
  } finally {
    await contextA.close();
    await contextB.close();
  }
});

test("a new task keeps its text while its save is still pending", async ({
  browser,
  browserName,
}) => {
  test.skip(browserName !== "chromium", "CPU throttling uses CDP");
  // It loads several tabs with a slowed-down CPU, until one has the actor id
  // it needs.
  test.slow();
  const contextA = await browser.newContext();
  const contextB = await browser.newContext();
  try {
    const pageA = await openTabWithActor(contextA, "earlier");

    const listTitle = `Pending ${Date.now()}`;
    await createList(pageA, listTitle);

    // Wait for the list and its tasks to reach the server before the second
    // client loads, so that client has data to merge while it saves.
    const pushed = pageA.waitForResponse(
      (response) =>
        response.url().includes("/sync/push") &&
        response.status() === 200 &&
        (response.request().postData() ?? "").includes("Existing 12"),
      { timeout: 15_000 }
    );
    for (let i = 1; i <= 12; i += 1) {
      await addTask(pageA, `Existing ${i}`);
    }
    await pushed;

    const pageB = await openTabWithActor(contextB, "later", async (page) => {
      const cdp = await contextB.newCDPSession(page);
      await cdp.send("Emulation.setCPUThrottlingRate", { rate: 6 });
    });
    await selectList(pageB, listTitle);
    await expect(taskItem(pageB, "Existing 1")).toBeVisible({
      timeout: 10_000,
    });

    await pageB.getByRole("button", { name: "Add task" }).click();
    const editor = pageB
      .locator(listItemsSelector)
      .locator(".text[contenteditable='true']")
      .first();
    await expect(editor).toBeVisible({ timeout: 10_000 });
    await editor.fill("Newest task");

    // While the new task's insert is still queued, a stale repository echo
    // must not blank the text the user typed.
    await pageB.evaluate(() => {
      const container = document.querySelector("[data-role='lists-container']");
      if (!container) throw new Error("lists container not found");
      const state = { sawText: false, blankFrames: 0 };
      (window as unknown as { __pendingText: typeof state }).__pendingText =
        state;
      const sample = () => {
        const first = container.querySelector(
          "ol.tasklist li:not(.placeholder):not([hidden]) .text"
        );
        if (!first) return;
        const text = (first.textContent ?? "").trim();
        if (text.length > 0) {
          state.sawText = true;
        } else if (state.sawText) {
          state.blankFrames += 1;
        }
      };
      new MutationObserver(sample).observe(container, {
        subtree: true,
        childList: true,
        characterData: true,
      });
      sample();
    });

    await pageB.keyboard.press("Escape");
    await expect(taskItem(pageB, "Newest task")).toBeVisible({
      timeout: 10_000,
    });
    await pageB.waitForTimeout(1500);

    const blankFrames = await pageB.evaluate(
      () =>
        (
          window as unknown as {
            __pendingText: { blankFrames: number };
          }
        ).__pendingText.blankFrames
    );
    expect(blankFrames).toBe(0);
  } finally {
    await contextA.close();
    await contextB.close();
  }
});

test("list reorder propagates to other clients", async ({ browser }) => {
  const contextA = await browser.newContext();
  const contextB = await browser.newContext();
  const pageA = await contextA.newPage();
  const pageB = await contextB.newPage();
  const sidebarNames = (page: Page) =>
    page
      .locator("[data-role='sidebar-list'] .sidebar-list-label")
      .allTextContents();
  try {
    await Promise.all([
      pageA.waitForResponse((response) =>
        response.url().includes("/sync/bootstrap")
      ),
      pageA.goto("/?sync=1&resetStorage=1"),
    ]);
    await Promise.all([
      pageB.waitForResponse((response) =>
        response.url().includes("/sync/bootstrap")
      ),
      pageB.goto("/?sync=1&resetStorage=1"),
    ]);

    await createList(pageA, "List A");
    await createList(pageA, "List B");
    await createList(pageA, "List C");
    await expect
      .poll(() => sidebarNames(pageB), { timeout: 10_000 })
      .toEqual(["List A", "List B", "List C"]);

    const items = pageA.locator("[data-role='sidebar-list'] li");
    await dragHandleToTarget(
      items.nth(2).locator(".sidebar-list-handle"),
      items.nth(0),
      { targetPosition: { x: 10, y: 2 } }
    );

    await expect
      .poll(() => sidebarNames(pageA), { timeout: 10_000 })
      .toEqual(["List C", "List A", "List B"]);
    await expect
      .poll(() => sidebarNames(pageB), { timeout: 10_000 })
      .toEqual(["List C", "List A", "List B"]);
  } finally {
    await contextA.close();
    await contextB.close();
  }
});

test("concurrent list reorders converge across clients", async ({
  browser,
}) => {
  const contextA = await browser.newContext();
  const contextB = await browser.newContext();
  const pageA = await contextA.newPage();
  const pageB = await contextB.newPage();
  const registryIds = (page: Page) =>
    page.evaluate(() =>
      (window as any).listsApp.repository
        .getRegistrySnapshot()
        .map((entry: { id: string }) => entry.id)
    );
  try {
    await Promise.all([
      pageA.waitForResponse((response) =>
        response.url().includes("/sync/bootstrap")
      ),
      pageA.goto("/?sync=1&resetStorage=1"),
    ]);
    await Promise.all([
      pageB.waitForResponse((response) =>
        response.url().includes("/sync/bootstrap")
      ),
      pageB.goto("/?sync=1&resetStorage=1"),
    ]);

    await createList(pageA, "List A");
    await createList(pageA, "List B");
    await createList(pageA, "List C");
    await createList(pageA, "List D");
    await expect
      .poll(() => registryIds(pageB), { timeout: 10_000 })
      .toHaveLength(4);

    // Both clients edit the same list to different positions while offline, so
    // their reorder operations carry the same Lamport clock.
    await contextA.setOffline(true);
    await contextB.setOffline(true);
    await pageA.evaluate(async () => {
      const repository = (window as any).listsApp.repository;
      const ids = repository
        .getRegistrySnapshot()
        .map((entry: { id: string }) => entry.id);
      await repository.reorderList(ids[2], { beforeId: ids[0] });
    });
    await pageB.evaluate(async () => {
      const repository = (window as any).listsApp.repository;
      const ids = repository
        .getRegistrySnapshot()
        .map((entry: { id: string }) => entry.id);
      await repository.reorderList(ids[2], { afterId: ids[3] });
    });
    await contextA.setOffline(false);
    await contextB.setOffline(false);

    // After both clients reconnect and exchange their reorders, they must agree
    // on a single order even though neither saw the other's move when it was made.
    await expect
      .poll(
        async () => {
          const [a, b] = await Promise.all([
            registryIds(pageA),
            registryIds(pageB),
          ]);
          return { converged: JSON.stringify(a) === JSON.stringify(b), a, b };
        },
        { timeout: 15_000 }
      )
      .toMatchObject({ converged: true });
  } finally {
    await contextA.close();
    await contextB.close();
  }
});

test("concurrent task completion and move converge after mixed edits", async ({
  browser,
}) => {
  const contextA = await browser.newContext();
  const contextB = await browser.newContext();
  const pageA = await contextA.newPage();
  const pageB = await contextB.newPage();
  const readTasks = (page: Page, listId: string) =>
    page.evaluate(
      (id) =>
        (window as any).listsApp.repository
          .getListSnapshot(id)
          .map((item: { id: string; text: string; done: boolean; note: string }) => ({
            id: item.id,
            text: item.text,
            done: item.done,
            note: item.note,
          })),
      listId
    );
  const readPositions = (page: Page, listId: string) =>
    page.evaluate((id) =>
      (window as any).listsApp.repository.getListSnapshot(id)
        .map((item: { id: string; pos: unknown }) => ({ id: item.id, pos: item.pos })), listId);
  try {
    await Promise.all([
      pageA.waitForResponse((r) => r.url().includes("/sync/bootstrap")),
      pageA.goto("/?sync=1&resetStorage=1"),
    ]);
    await Promise.all([
      pageB.waitForResponse((r) => r.url().includes("/sync/bootstrap")),
      pageB.goto("/?sync=1&resetStorage=1"),
    ]);
    const title = `Task order ${Date.now()}`;
    await createList(pageA, title);
    await selectList(pageB, title);
    const listId = await pageA.evaluate(
      (name) =>
        (window as any).listsApp.repository
          .getRegistrySnapshot()
          .find((entry: { id: string; title: string }) => entry.title === name)
          .id,
      title
    );
    await pageA.evaluate(async (id) => {
      const repo = (window as any).listsApp.repository;
      await repo.insertTask(id, { itemId: "alpha", text: "Alpha" });
      await repo.insertTask(id, {
        itemId: "beta",
        text: "Beta",
        afterId: "alpha",
      });
      await repo.insertTask(id, {
        itemId: "gamma",
        text: "Gamma",
        afterId: "beta",
      });
      await repo.insertTask(id, {
        itemId: "removed",
        text: "Removed",
        afterId: "gamma",
      });
      await repo.updateTask(id, "gamma", { done: true });
      await repo.removeTask(id, "removed");
    }, listId);
    await expect.poll(() => readTasks(pageB, listId)).toEqual([
      { id: "alpha", text: "Alpha", done: false, note: "" },
      { id: "beta", text: "Beta", done: false, note: "" },
      { id: "gamma", text: "Gamma", done: true, note: "" },
    ]);

    await contextA.setOffline(true);
    await contextB.setOffline(true);
    await pageA.evaluate(async (id) => {
      await (window as any).listsApp.repository.moveTaskWithinList(id, "beta", {
        beforeId: "alpha",
      });
      await (window as any).listsApp.repository.updateTask(id, "beta", {
        text: "Beta edited",
        note: "From desktop",
      });
    }, listId);
    await pageB.evaluate(async (id) => {
      await (window as any).listsApp.repository.updateTask(id, "beta", { done: true });
    }, listId);
    await contextA.setOffline(false);
    await contextB.setOffline(false);

    const expected = [
      { id: "beta", text: "Beta edited", done: true, note: "From desktop" },
      { id: "alpha", text: "Alpha", done: false, note: "" },
      { id: "gamma", text: "Gamma", done: true, note: "" },
    ];
    await expect.poll(() => readTasks(pageA, listId), { timeout: 15_000 }).toEqual(expected);
    await expect.poll(() => readTasks(pageB, listId), { timeout: 15_000 }).toEqual(expected);
    await expect.poll(async () => {
      const [a, b] = await Promise.all([readPositions(pageA, listId), readPositions(pageB, listId)]);
      return JSON.stringify(a) === JSON.stringify(b);
    }).toBe(true);
    await pageB.goto("/?sync=1");
    await pageB.waitForFunction(() => Boolean((window as any).listsApp?.repository));
    await expect.poll(() => readTasks(pageB, listId), { timeout: 15_000 }).toEqual(expected);
  } finally {
    await contextA.close();
    await contextB.close();
  }
});

test("an offline edit syncs after its client closes and restarts", async ({ browser }) => {
  const contextA = await browser.newContext();
  const contextB = await browser.newContext();
  const pageA = await contextA.newPage();
  const pageB = await contextB.newPage();
  try {
    await Promise.all([
      pageA.waitForResponse((r) => r.url().includes("/sync/bootstrap")),
      pageA.goto("/?sync=1&resetStorage=1"),
    ]);
    await Promise.all([
      pageB.waitForResponse((r) => r.url().includes("/sync/bootstrap")),
      pageB.goto("/?sync=1&resetStorage=1"),
    ]);
    const title = `Restart ${Date.now()}`;
    const itemId = crypto.randomUUID();
    await createList(pageA, title);
    await selectList(pageB, title);
    const listId = await pageA.evaluate((name) =>
      (window as any).listsApp.repository.getRegistrySnapshot()
        .find((entry: { id: string; title: string }) => entry.title === name).id, title);

    await contextB.setOffline(true);
    await pageB.evaluate(async ({ listId, itemId }) => {
      await (window as any).listsApp.repository.insertTask(listId, {
        itemId,
        text: "Edited while offline",
        note: "Survives restart",
      });
    }, { listId, itemId });
    await pageB.close();
    await contextB.setOffline(false);

    const restarted = await contextB.newPage();
    await restarted.goto("/?sync=1");
    await expect.poll(() => restarted.evaluate((id) =>
      (window as any).listsApp?.repository?.getListSnapshot(id)
        .map((item: { id: string }) => item.id) ?? [], listId),
    { timeout: 15_000 }).toContain(itemId);
    await expect.poll(() => pageA.evaluate((id) =>
      (window as any).listsApp.repository.getListSnapshot(id)
        .map((item: { id: string; text: string; note: string }) => ({
          id: item.id,
          text: item.text,
          note: item.note,
        })), listId),
    { timeout: 15_000 }).toContainEqual({
      id: itemId,
      text: "Edited while offline",
      note: "Survives restart",
    });
  } finally {
    await contextA.close();
    await contextB.close();
  }
});

test("imported snapshot replaces an open client's order and survives its reload", async ({ browser }) => {
  const contextA = await browser.newContext();
  const contextB = await browser.newContext();
  const pageA = await contextA.newPage();
  const pageB = await contextB.newPage();
  const readOrder = (page: Page, listId: string) =>
    page.evaluate((id) =>
      (window as any).listsApp?.repository?.getListSnapshot(id)
        .map((item: { id: string }) => item.id) ?? [], listId);
  try {
    await Promise.all([
      pageA.waitForResponse((r) => r.url().includes("/sync/bootstrap")),
      pageA.goto("/?sync=1&resetStorage=1"),
    ]);
    await Promise.all([
      pageB.waitForResponse((r) => r.url().includes("/sync/bootstrap")),
      pageB.goto("/?sync=1&resetStorage=1"),
    ]);
    const title = `Snapshot import ${Date.now()}`;
    await createList(pageA, title);
    await selectList(pageB, title);
    const listId = await pageA.evaluate((name) =>
      (window as any).listsApp.repository.getRegistrySnapshot()
        .find((entry: { id: string; title: string }) => entry.title === name).id, title);
    await pageA.evaluate(async (id) => {
      const repo = (window as any).listsApp.repository;
      await repo.insertTask(id, { itemId: "first", text: "First" });
      await repo.insertTask(id, { itemId: "second", text: "Second", afterId: "first" });
    }, listId);
    await expect.poll(() => readOrder(pageB, listId)).toEqual(["first", "second"]);

    const exported = await pageA.evaluate(() =>
      (window as any).listsApp.repository.exportSnapshotData());
    const snapshot = buildExportSnapshot(exported);
    snapshot.data.lists.find((list) => list.listId === listId)?.items.reverse();
    const snapshotText = stringifyExportSnapshot(snapshot);
    pageA.once("dialog", (dialog) => dialog.accept());
    const [resetResponse] = await Promise.all([
      pageA.waitForResponse((r) => r.url().includes("/sync/reset") && r.request().method() === "POST"),
      pageA.locator("[data-role='import-snapshot-input']").setInputFiles({
        name: "reordered.json",
        mimeType: "application/json",
        buffer: Buffer.from(snapshotText),
      }),
    ]);
    expect(resetResponse.ok()).toBe(true);
    await expect.poll(() => readOrder(pageA, listId)).toEqual(["second", "first"]);
    await expect.poll(() => readOrder(pageB, listId), { timeout: 10_000 })
      .toEqual(["second", "first"]);
    await pageB.goto("/?sync=1");
    await expect.poll(() => readOrder(pageB, listId), { timeout: 10_000 })
      .toEqual(["second", "first"]);
  } finally {
    await contextA.close();
    await contextB.close();
  }
});

const taskTexts = (page: Page) => page.locator(listItemsSelector).locator(".text");

test("the task being edited stays editable when another device moves it", async ({
  browser,
}) => {
  const contextA = await browser.newContext();
  const contextB = await browser.newContext();
  const pageA = await contextA.newPage();
  const pageB = await contextB.newPage();
  try {
    for (const page of [pageA, pageB]) {
      await Promise.all([
        page.waitForResponse((response) => response.url().includes("/sync/bootstrap")),
        page.goto("/?sync=1"),
      ]);
    }
    const listTitle = `Moved while editing ${Date.now()}`;
    await createList(pageA, listTitle);
    await addTask(pageA, "First");
    await addTask(pageA, "Second");
    await selectList(pageB, listTitle);
    await expect(taskTexts(pageB)).toHaveText(["Second", "First"]);

    await taskItem(pageA, "Second").locator(".text").click();
    await pageA.keyboard.press("End");
    await taskItem(pageB, "Second").locator(".text").click();
    await pageB.keyboard.press("ControlOrMeta+ArrowDown");
    await pageB.keyboard.press("Escape");
    await expect(taskTexts(pageA)).toHaveText(["First", "Second"]);

    await pageA.keyboard.type(" task");
    await expect(taskTexts(pageA)).toHaveText(["First", "Second task"]);
    await expect(taskTexts(pageB)).toHaveText(["First", "Second task"]);
  } finally {
    await contextA.close();
    await contextB.close();
  }
});

test("an edit right after another device changed the task is saved", async ({ browser }) => {
  const contextA = await browser.newContext();
  const contextB = await browser.newContext();
  const pageA = await contextA.newPage();
  const pageB = await contextB.newPage();
  try {
    for (const page of [pageA, pageB]) {
      await Promise.all([
        page.waitForResponse((response) => response.url().includes("/sync/bootstrap")),
        page.goto("/?sync=1"),
      ]);
    }
    const listTitle = `Changed while editing ${Date.now()}`;
    await createList(pageA, listTitle);
    await addTask(pageA, "Task");
    await selectList(pageB, listTitle);
    await expect(taskTexts(pageB)).toHaveText(["Task"]);

    await taskItem(pageA, "Task").locator(".text").click();
    await pageA.keyboard.press("End");
    await taskItem(pageB, "Task").locator(".text").click();
    await pageB.keyboard.press("End");
    await pageB.keyboard.type("z");
    await pageB.keyboard.press("Escape");
    await expect(taskTexts(pageA)).toHaveText(["Taskz"]);

    // Deleting the "z" makes the text what it was before the other device
    // changed it.
    await pageA.keyboard.press("End");
    await pageA.keyboard.press("Backspace");
    await expect(taskTexts(pageA)).toHaveText(["Task"]);
    await expect(taskTexts(pageB)).toHaveText(["Task"]);
  } finally {
    await contextA.close();
    await contextB.close();
  }
});

test("a task restored by redo is still there after a reload", async ({ page }) => {
  await Promise.all([
    page.waitForResponse((response) => response.url().includes("/sync/bootstrap")),
    page.goto("/?sync=1"),
  ]);
  const listTitle = `Redo ${Date.now()}`;
  await createList(page, listTitle);
  await page.getByRole("button", { name: "Add task" }).click();
  await page.keyboard.press("Escape");
  await expect(taskTexts(page)).toHaveCount(1);
  const sidebar = page.locator("[data-role='sidebar']");
  await sidebar.getByRole("button", { name: "Undo", exact: true }).click();
  await expect(taskTexts(page)).toHaveCount(0);
  await sidebar.getByRole("button", { name: "Redo", exact: true }).click();
  await expect(taskTexts(page)).toHaveCount(1);

  await page.reload();
  await selectList(page, listTitle);
  await expect(taskTexts(page)).toHaveCount(1);
});

test("redo puts a task back after its neighbour when another device swapped its neighbours", async ({
  browser,
}) => {
  const contextA = await browser.newContext();
  const contextB = await browser.newContext();
  const pageA = await contextA.newPage();
  const pageB = await contextB.newPage();
  const errors: string[] = [];
  pageA.on("pageerror", (error) => errors.push(error.message));
  try {
    for (const page of [pageA, pageB]) {
      await Promise.all([
        page.waitForResponse((response) => response.url().includes("/sync/bootstrap")),
        page.goto("/?sync=1"),
      ]);
    }
    const listTitle = `Redo between swapped tasks ${Date.now()}`;
    await createList(pageA, listTitle);
    await addTask(pageA, "Bottom");
    await addTask(pageA, "Top");
    await taskItem(pageA, "Top").locator(".text").click();
    await pageA.keyboard.press("End");
    await pageA.keyboard.press("Enter");
    await pageA.keyboard.type("Middle");
    await pageA.keyboard.press("Escape");
    await expect(taskTexts(pageA)).toHaveText(["Top", "Middle", "Bottom"]);
    const sidebar = pageA.locator("[data-role='sidebar']");
    const undo = sidebar.getByRole("button", { name: "Undo", exact: true });
    const redo = sidebar.getByRole("button", { name: "Redo", exact: true });
    await undo.click();
    await undo.click();
    await expect(taskTexts(pageA)).toHaveText(["Top", "Bottom"]);

    await selectList(pageB, listTitle);
    await expect(taskTexts(pageB)).toHaveText(["Top", "Bottom"]);
    await taskItem(pageB, "Bottom").locator(".text").click();
    await pageB.keyboard.press("ControlOrMeta+ArrowUp");
    await pageB.keyboard.press("Escape");
    await expect(taskTexts(pageA)).toHaveText(["Bottom", "Top"]);

    await redo.click();
    await redo.click();
    await expect(taskTexts(pageA)).toHaveText(["Bottom", "Top", "Middle"]);
    await expect(taskTexts(pageB)).toHaveText(["Bottom", "Top", "Middle"]);
    expect(errors).toEqual([]);
  } finally {
    await contextA.close();
    await contextB.close();
  }
});

test("the task being edited moves after another device ticked it off", async ({ browser }) => {
  const contextA = await browser.newContext();
  const contextB = await browser.newContext();
  const pageA = await contextA.newPage();
  const pageB = await contextB.newPage();
  try {
    for (const page of [pageA, pageB]) {
      await Promise.all([
        page.waitForResponse((response) => response.url().includes("/sync/bootstrap")),
        page.goto("/?sync=1"),
      ]);
    }
    const listTitle = `Ticked while editing ${Date.now()}`;
    await createList(pageA, listTitle);
    await addTask(pageA, "Other");
    await addTask(pageA, "Mine");
    await selectList(pageB, listTitle);
    await expect(taskTexts(pageB)).toHaveText(["Mine", "Other"]);

    await taskItem(pageA, "Mine").locator(".text").click();
    await taskItem(pageB, "Mine").locator("input.done-toggle").click();
    // The task being edited stays in view, ticked off.
    await expect(taskItem(pageA, "Mine").locator("input.done-toggle")).toBeChecked();
    await expect(taskItem(pageA, "Mine").locator(".text")).toHaveAttribute(
      "contenteditable",
      "true"
    );

    await pageA.keyboard.press("ControlOrMeta+ArrowDown");
    await expect(taskTexts(pageA)).toHaveText(["Other", "Mine"]);
  } finally {
    await contextA.close();
    await contextB.close();
  }
});

test("a task another device deleted while it was edited shows that device's edits once restored", async ({
  browser,
}) => {
  const contextA = await browser.newContext();
  const contextB = await browser.newContext();
  const pageA = await contextA.newPage();
  const pageB = await contextB.newPage();
  try {
    for (const page of [pageA, pageB]) {
      await Promise.all([
        page.waitForResponse((response) => response.url().includes("/sync/bootstrap")),
        page.goto("/?sync=1"),
      ]);
    }
    const listTitle = `Restored after delete ${Date.now()}`;
    await createList(pageA, listTitle);
    await selectList(pageB, listTitle);
    await pageA.getByRole("button", { name: "Add task" }).click();
    await expect(taskTexts(pageB)).toHaveText([""]);

    // The other device deletes the task while this one still edits it.
    await pageB.locator(listItemsSelector).first().locator(".text").click();
    await pageB.keyboard.press("ControlOrMeta+Shift+Backspace");
    await expect(taskTexts(pageA)).toHaveCount(0);

    const sidebar = pageA.locator("[data-role='sidebar']");
    await sidebar.getByRole("button", { name: "Undo", exact: true }).click();
    await sidebar.getByRole("button", { name: "Redo", exact: true }).click();
    await expect(taskTexts(pageA)).toHaveText([""]);
    await expect(taskTexts(pageB)).toHaveText([""]);

    await pageB.locator(listItemsSelector).first().locator(".text").click();
    await pageB.keyboard.press("End");
    await pageB.keyboard.type("z");
    await pageB.keyboard.press("Escape");
    await expect(taskTexts(pageB)).toHaveText(["z"]);
    await expect(taskTexts(pageA)).toHaveText(["z"]);
  } finally {
    await contextA.close();
    await contextB.close();
  }
});

test("tasks added while the server comes back reach other devices", async ({ browser }) => {
  // It types 40 tasks with a slowed-down CPU.
  test.slow();
  const contextA = await browser.newContext();
  const contextB = await browser.newContext();
  const pageA = await contextA.newPage();
  const pageB = await contextB.newPage();
  const syncOn = () => pageA.evaluate(() => (window as any).listsApp.repository.isSyncEnabled());
  try {
    for (const page of [pageA, pageB]) {
      await Promise.all([
        page.waitForResponse((response) => response.url().includes("/sync/bootstrap")),
        page.goto("/?sync=1"),
      ]);
    }
    const listTitle = `Server back ${Date.now()}`;
    await createList(pageA, listTitle);
    await selectList(pageB, listTitle);
    const cdp = await contextA.newCDPSession(pageA);
    await cdp.send("Emulation.setCPUThrottlingRate", { rate: 4 });

    // The server cannot be reached: sync turns off, and the app checks again later.
    const unreachable = /\/(sync\/|healthz)/;
    await pageA.route(unreachable, (route) => route.abort());
    await pageA.getByRole("button", { name: "Add task" }).click();
    await pageA.keyboard.type("Offline");
    await expect.poll(syncOn, { timeout: 10_000 }).toBe(false);

    // The server is back. Tasks are added while sync turns on again.
    await pageA.unroute(unreachable);
    const expected = ["Offline"];
    for (let i = 0; i < 40; i += 1) {
      await pageA.keyboard.press("Enter");
      await pageA.keyboard.type(`Task ${i}`);
      expected.push(`Task ${i}`);
    }
    await pageA.keyboard.press("Escape");
    await expect.poll(syncOn, { timeout: 15_000 }).toBe(true);

    const sorted = async (page: Page) => (await taskTexts(page).allTextContents()).sort();
    await expect.poll(() => sorted(pageA)).toEqual([...expected].sort());
    await expect.poll(() => sorted(pageB), { timeout: 20_000 }).toEqual([...expected].sort());
  } finally {
    await contextA.close();
    await contextB.close();
  }
});

test("sync requests from another site or port are rejected", async ({ page }) => {
  await page.goto("/");
  const push = (headers: Record<string, string>) =>
    page.request.post("/sync/push", { headers, data: {}, failOnStatusCode: false });
  const otherPort = new URL(page.url());
  otherPort.port = String(Number(otherPort.port) + 1);

  expect((await push({ "Sec-Fetch-Site": "cross-site" })).status()).toBe(403);
  expect((await push({ Origin: "https://evil.example" })).status()).toBe(403);
  expect((await push({ Origin: otherPort.origin })).status()).toBe(403);
  // A request of the app itself gets past the check; the empty push is
  // then refused as incomplete.
  expect((await push({ "Sec-Fetch-Site": "same-origin" })).status()).toBe(400);
});

test("edits from two tabs of one browser both reach another device", async ({
  browser,
}) => {
  // Two tabs share the browser's storage. Each must still be a client of its
  // own: when both tabs edited a list before seeing each other's edit, the
  // server used to take the second edit for the first and drop it. The
  // service worker is blocked, as it would take sync requests past the
  // page's routes.
  const context = await browser.newContext({ serviceWorkers: "block" });
  const otherDevice = await browser.newContext();
  try {
    const tabA = await context.newPage();
    await Promise.all([
      tabA.waitForResponse((response) =>
        response.url().includes("/sync/bootstrap")
      ),
      tabA.goto("/"),
    ]);
    const listTitle = `Two tabs ${Date.now()}`;
    const listPushed = tabA.waitForResponse(
      (response) =>
        response.url().includes("/sync/push") &&
        response.ok() &&
        (response.request().postData() ?? "").includes(listTitle)
    );
    await createList(tabA, listTitle);
    await listPushed;

    const tabB = await context.newPage();
    // Tab B has not heard of tab A's next edit yet when it makes its own, as
    // when it sits in the background: it gets no word from the other tabs and
    // pulls nothing new.
    await tabB.addInitScript(() => {
      window.BroadcastChannel = class {
        onmessage = null;
        postMessage() {}
        close() {}
      } as unknown as typeof BroadcastChannel;
    });
    await tabB.goto("/");
    await selectList(tabB, listTitle);

    const isPull = (url: URL) => url.pathname === "/sync/pull";
    await tabB.route(isPull, async (route) => {
      const since = Number(new URL(route.request().url()).searchParams.get("since"));
      const response = await route.fetch();
      const body = await response.json();
      await route.fulfill({
        response,
        json: { ...body, serverSeq: since, ops: [] },
      });
    });

    const fromA = `From tab A ${crypto.randomUUID()}`;
    const fromB = `From tab B ${crypto.randomUUID()}`;
    // The tabs share the outbox, so either tab may send a change.
    const pushed = (text: string) =>
      context.waitForEvent("response", (response) =>
        response.url().includes("/sync/push") &&
        response.ok() &&
        (response.request().postData() ?? "").includes(text)
      );
    const pushedA = pushed(fromA);
    await addTask(tabA, fromA);
    await pushedA;
    const pushedB = pushed(fromB);
    await addTask(tabB, fromB);
    await pushedB;
    await tabB.unroute(isPull);

    const device = await otherDevice.newPage();
    await Promise.all([
      device.waitForResponse((response) =>
        response.url().includes("/sync/bootstrap")
      ),
      device.goto("/"),
    ]);
    await selectList(device, listTitle);
    await expect(taskItem(device, fromA)).toBeVisible({ timeout: 10_000 });
    await expect(taskItem(device, fromB)).toBeVisible({ timeout: 10_000 });

    // The tabs end up with both edits too.
    await expect(taskItem(tabA, fromB)).toBeVisible({ timeout: 10_000 });
    await expect(taskItem(tabB, fromA)).toBeVisible({ timeout: 10_000 });
  } finally {
    await context.close();
    await otherDevice.close();
  }
});

/** Whether anything the app stored in this browser mentions `text`. */
function storedDataMentions(page: Page, text: string) {
  return page.evaluate(
    (text) =>
      new Promise<boolean>((resolve, reject) => {
        const open = indexedDB.open("protoLists");
        open.onerror = () => reject(open.error);
        open.onsuccess = () => {
          const db = open.result;
          const names = Array.from(db.objectStoreNames);
          const transaction = db.transaction(names);
          const found: unknown[] = [];
          names.forEach((name) => {
            const all = transaction.objectStore(name).getAll();
            all.onsuccess = () => found.push(all.result);
          });
          transaction.oncomplete = () => {
            db.close();
            resolve(JSON.stringify(found).includes(text));
          };
          transaction.onerror = () => reject(transaction.error);
        };
      }),
    text
  );
}

test("offline edits from two tabs of one browser are all kept and synced", async ({
  browser,
}) => {
  // Two tabs share the browser's storage. Each saved the stored outbox and
  // the list's state as a whole from what it had in memory, so the tab that
  // saved last erased the other tab's change, which then never got sent.
  const context = await browser.newContext();
  const otherDevice = await browser.newContext();
  try {
    const tabA = await context.newPage();
    await Promise.all([
      tabA.waitForResponse((response) =>
        response.url().includes("/sync/bootstrap")
      ),
      tabA.goto("/"),
    ]);
    const listTitle = `Offline tabs ${Date.now()}`;
    const listPushed = tabA.waitForResponse(
      (response) =>
        response.url().includes("/sync/push") &&
        response.ok() &&
        (response.request().postData() ?? "").includes(listTitle)
    );
    await createList(tabA, listTitle);
    await listPushed;
    const tabB = await context.newPage();
    await tabB.goto("/");
    await selectList(tabB, listTitle);

    await context.setOffline(true);
    const fromA = `From tab A ${crypto.randomUUID()}`;
    const fromB = `From tab B ${crypto.randomUUID()}`;
    await addTask(tabA, fromA);
    await expect.poll(() => storedDataMentions(tabA, fromA)).toBe(true);
    await addTask(tabB, fromB);
    await expect.poll(() => storedDataMentions(tabB, fromB)).toBe(true);
    // Tab A closes before it could send its change.
    await tabA.close();
    await context.setOffline(false);

    const device = await otherDevice.newPage();
    await device.goto("/");
    await selectList(device, listTitle);
    await expect(taskItem(device, fromB)).toBeVisible({ timeout: 10_000 });
    await expect(taskItem(device, fromA)).toBeVisible({ timeout: 10_000 });

    await tabB.reload();
    await selectList(tabB, listTitle);
    await expect(taskItem(tabB, fromA)).toBeVisible({ timeout: 10_000 });
    await expect(taskItem(tabB, fromB)).toBeVisible();
  } finally {
    await context.close();
    await otherDevice.close();
  }
});
