import { Page, Locator } from "@playwright/test";
import { readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  buildExportSnapshot,
  stringifyExportSnapshot,
} from "../src/app/export-snapshot.js";
import type { ListState, RegistryState } from "../src/types/domain.js";
import { test, expect } from "./fixtures";
import { dragHandleToTarget } from "./helpers/drag";
import { acceptComposition, pressWhileComposing } from "./helpers/ime";
import { openListsPanel, openSidebarOptions } from "./helpers/sidebar";

const listItemsSelector =
  "[data-role='lists-container'] .list-section.is-visible ol.tasklist li:not(.placeholder):not([hidden])";

function showDoneToggle(page: Page) {
  return page
    .locator("[data-role='lists-container'] .list-section.is-active")
    .locator(".tasklist-show-done-toggle");
}

function globalSearchInput(page: Page) {
  return page.getByRole("searchbox", { name: "Global search" });
}

function writeSnapshotFile(payload: string) {
  const filename = `tasklist-snapshot-${Date.now()}.json`;
  const path = join(tmpdir(), filename);
  writeFileSync(path, payload, "utf8");
  return path;
}

async function expectCaretVisible(_page: Page, target: Locator) {
  const caretInfo = await target.evaluate((el) => {
    const element = el as HTMLElement;
    const selection = element.ownerDocument.getSelection();
    if (!selection || selection.rangeCount === 0) {
      return { ok: false, reason: "no-selection" };
    }
    const range = selection.getRangeAt(0);
    const rect = range.getBoundingClientRect();
    const style = window.getComputedStyle(element);
    return {
      ok: true,
      active: document.activeElement === element,
      contenteditable: element.getAttribute("contenteditable"),
      isContentEditable: element.isContentEditable,
      collapsed: range.collapsed,
      inElement:
        element.contains(range.startContainer) &&
        element.contains(range.endContainer),
      caretColor: style.caretColor,
      rectHeight: rect.height,
    };
  });

  expect(caretInfo.ok).toBe(true);
  if (caretInfo.ok) {
    expect(caretInfo.active).toBe(true);
    expect(caretInfo.contenteditable).toBe("true");
    expect(caretInfo.isContentEditable).toBe(true);
    expect(caretInfo.collapsed).toBe(true);
    expect(caretInfo.inElement).toBe(true);
    expect(caretInfo.caretColor).not.toBe("transparent");
    expect(caretInfo.rectHeight).toBeGreaterThan(0);
  }
}

async function dragReorderTask(
  _page: Page,
  source: Locator,
  target: Locator
) {
  // Drag from the dedicated handle so we don't accidentally enter edit mode
  // (editing is triggered on pointerdown for Firefox caret correctness).
  await dragHandleToTarget(source.locator(".handle"), target);
}

async function touchDragReorderTask(source: Locator, target: Locator) {
  const handle = source.locator(".handle");
  await handle.scrollIntoViewIfNeeded();
  await target.scrollIntoViewIfNeeded();
  const [handleBox, targetBox] = await Promise.all([
    handle.boundingBox(),
    target.boundingBox(),
  ]);
  if (!handleBox || !targetBox) {
    throw new Error("Unable to resolve touch drag bounds");
  }
  const start = {
    x: handleBox.x + Math.min(8, handleBox.width / 2),
    y: handleBox.y + Math.min(12, handleBox.height / 2),
  };
  const end = {
    x: targetBox.x + Math.min(8, targetBox.width / 2),
    y: targetBox.y + Math.min(targetBox.height - 2, 12),
  };

  await handle.evaluate(
    (node, points) => {
      const createTouch = (point: { x: number; y: number }) =>
        new Touch({
          identifier: 1,
          target: node,
          clientX: point.x,
          clientY: point.y,
        });
      const dispatch = (
        type: "touchstart" | "touchmove" | "touchend",
        point: { x: number; y: number }
      ) => {
        const touch = createTouch(point);
        node.dispatchEvent(
          new TouchEvent(type, {
            bubbles: true,
            cancelable: type !== "touchend",
            touches: type === "touchend" ? [] : [touch],
            targetTouches: type === "touchend" ? [] : [touch],
            changedTouches: [touch],
          })
        );
      };
      dispatch("touchstart", points.start);
      dispatch("touchmove", {
        x: points.start.x,
        y: points.start.y + Math.sign(points.end.y - points.start.y) * 24,
      });
      dispatch("touchmove", points.end);
      dispatch("touchend", points.end);
    },
    { start, end }
  );
}

// The swipe tray opens once the swipe passes half its measured width, and that
// width is clamped to at most 180px. Swiping this far opens it regardless of the
// measured width, which shifts while the tray's max-width/padding transition runs
// (e.g. right after setViewportSize switches to the mobile layout).
const SWIPE_OPEN_DISTANCE = 120;

async function swipeLeftToOpenActions(target: Locator) {
  await target.scrollIntoViewIfNeeded();
  const box = await target.boundingBox();
  if (!box) {
    throw new Error("Unable to resolve swipe bounds");
  }
  const start = {
    x: box.x + box.width * 0.5,
    y: box.y + box.height * 0.5,
  };
  const end = { x: start.x - SWIPE_OPEN_DISTANCE, y: start.y };
  await target.evaluate(
    (node, points) => {
      const createTouch = (point: { x: number; y: number }) =>
        new Touch({
          identifier: 1,
          target: node,
          clientX: point.x,
          clientY: point.y,
        });
      const dispatch = (
        type: "touchstart" | "touchmove" | "touchend",
        point: { x: number; y: number }
      ) => {
        const touch = createTouch(point);
        node.dispatchEvent(
          new TouchEvent(type, {
            bubbles: true,
            cancelable: type !== "touchend",
            touches: type === "touchend" ? [] : [touch],
            targetTouches: type === "touchend" ? [] : [touch],
            changedTouches: [touch],
          })
        );
      };
      dispatch("touchstart", points.start);
      dispatch("touchmove", { x: points.start.x - 20, y: points.start.y });
      dispatch("touchmove", points.end);
      dispatch("touchend", points.end);
    },
    { start, end }
  );
}

async function startSwipeLeft(target: Locator, distance = 48) {
  await target.scrollIntoViewIfNeeded();
  const box = await target.boundingBox();
  if (!box) {
    throw new Error("Unable to resolve swipe bounds");
  }
  const start = {
    x: box.x + box.width * 0.5,
    y: box.y + box.height * 0.5,
  };
  const move = { x: start.x - distance, y: start.y };
  await target.evaluate(
    (node, points) => {
      const createTouch = (point: { x: number; y: number }) =>
        new Touch({
          identifier: 1,
          target: node,
          clientX: point.x,
          clientY: point.y,
        });
      const dispatch = (
        type: "touchstart" | "touchmove",
        point: { x: number; y: number }
      ) => {
        const touch = createTouch(point);
        node.dispatchEvent(
          new TouchEvent(type, {
            bubbles: true,
            cancelable: true,
            touches: [touch],
            targetTouches: [touch],
            changedTouches: [touch],
          })
        );
      };
      dispatch("touchstart", points.start);
      dispatch("touchmove", points.move);
    },
    { start, move }
  );
  return { start, move };
}

async function finishTouch(target: Locator, point: { x: number; y: number }) {
  await target.evaluate((node, endPoint) => {
    const touch = new Touch({
      identifier: 1,
      target: node,
      clientX: endPoint.x,
      clientY: endPoint.y,
    });
    node.dispatchEvent(
      new TouchEvent("touchend", {
        bubbles: true,
        cancelable: false,
        touches: [],
        targetTouches: [],
        changedTouches: [touch],
      })
    );
  }, point);
}

async function dragTaskToSidebarTarget(
  _page: Page,
  sourceItem: Locator,
  target: Locator
) {
  await dragHandleToTarget(sourceItem.locator(".handle"), target);
}

async function getSidebarListNames(page: Page) {
  return page
    .locator("[data-role='sidebar-list'] .sidebar-list-label")
    .allTextContents();
}

async function getSidebarCountForList(page: Page, name: string) {
  const listItem = page
    .locator("[data-role='sidebar-list'] li")
    .filter({ hasText: name })
    .first();
  const countText = await listItem.locator(".sidebar-list-count").innerText();
  if (!countText || countText.trim() === "Empty") {
    return 0;
  }
  const parsed = Number.parseInt(countText.replace(/[^\d]/g, ""), 10);
  return Number.isFinite(parsed) ? parsed : 0;
}

async function setShowDone(page: Page, value: boolean) {
  const toggle = showDoneToggle(page);
  if (value) {
    await toggle.check();
  } else {
    await toggle.uncheck();
  }
  return toggle;
}

async function gotoWithSnapshot(page: Page, url: string) {
  await page.goto(url);
  // Until the app has started, it ignores the file.
  await page.waitForFunction(() => window.listsApp);
  const demoSnapshotPath = join(
    process.cwd(),
    "tests",
    "fixtures",
    "demo-snapshot.json"
  );
  page.once("dialog", (dialog) => dialog.accept());
  const fileInput = page.locator("[data-role='import-snapshot-input']");
  await fileInput.setInputFiles(demoSnapshotPath);
  const prototypeListButton = page
    .locator("[data-role='sidebar-list'] .sidebar-list-button")
    .filter({ hasText: "Prototype Tasks" })
    .first();
  await expect(prototypeListButton).toBeAttached({ timeout: 10_000 });
  // Narrow screens fold the lists behind the list title.
  if (!(await prototypeListButton.isVisible())) {
    await openListsPanel(page);
  }
  await expect(prototypeListButton).toBeVisible();
  await prototypeListButton.click();
  await expect(page.locator("[data-role='active-list-title']")).toHaveText(
    "Prototype Tasks"
  );
}

async function addTask(page: Page, text: string) {
  await page.getByRole("button", { name: "Add task" }).click();
  const editor = page.locator(listItemsSelector).first().locator(".text");
  await expect(editor).toHaveAttribute("contenteditable", "true");
  await editor.fill(text);
  await page.keyboard.press("Escape");
  await expect(editor).not.toHaveAttribute("contenteditable", "true");
  return editor;
}

async function addBlankTask(page: Page) {
  await page.getByRole("button", { name: "Add task" }).click();
  const editor = page.locator(listItemsSelector).first().locator(".text");
  await expect(editor).toHaveAttribute("contenteditable", "true");
  await page.keyboard.press("Escape");
  await expect(editor).not.toHaveAttribute("contenteditable", "true");
  return editor;
}

async function addNoteToFirstTask(page: Page, noteText: string) {
  const item = page.locator(listItemsSelector).first();
  await item.locator(".text").click();
  await item.locator(".task-note-toggle").click();
  const noteInput = item.locator(".task-note-input");
  await expect(noteInput).toBeVisible();
  await noteInput.fill(noteText);
  return item;
}

async function getItemId(editor: Locator) {
  return editor.locator("xpath=ancestor::li[1]").getAttribute("data-item-id");
}

async function setCaretPosition(target: Locator, position: number) {
  await target.evaluate((el, offset) => {
    const selection = el.ownerDocument.getSelection();
    if (!selection) return;
    const textNode =
      el.firstChild && el.firstChild.nodeType === Node.TEXT_NODE
        ? (el.firstChild as Text)
        : null;
    if (!textNode) return;
    const safeOffset = Math.max(
      0,
      Math.min(offset ?? 0, textNode.textContent?.length ?? 0)
    );
    const range = el.ownerDocument.createRange();
    range.setStart(textNode, safeOffset);
    range.collapse(true);
    selection.removeAllRanges();
    selection.addRange(range);
  }, position);
}

async function getCaretOffset(target: Locator) {
  return target.evaluate((el) => {
    const selection = el.ownerDocument.getSelection();
    if (!selection || selection.rangeCount === 0) return null;
    const range = selection.getRangeAt(0);
    if (!el.contains(range.startContainer)) return null;
    const pre = range.cloneRange();
    pre.selectNodeContents(el);
    pre.setEnd(range.startContainer, range.startOffset);
    const offset = pre.toString().length;
    pre.detach?.();
    return offset;
  });
}

async function getNormalizedText(target: Locator) {
  const text = await target.textContent();
  return (text ?? "").replace(/\u00a0/g, " ");
}

async function pressUndo(page: Page) {
  await page.keyboard.press("Control+Z");
}

async function pressRedo(page: Page) {
  await page.keyboard.press("Control+Shift+Z");
}

test("loads without console errors", async ({ page }) => {
  const errors: string[] = [];
  page.on("pageerror", (err) => {
    errors.push(`pageerror: ${err.message}\n${err.stack || ""}`);
  });
  page.on("console", (msg) => {
    if (msg.type() === "error") {
      errors.push(`console error: ${msg.text()}`);
    }
  });

  await gotoWithSnapshot(page, "/?resetStorage=1");
  await expect(page.locator("[data-role='active-list-title']")).toHaveText(
    "Prototype Tasks"
  );
  await expect(page.locator(listItemsSelector).first()).toBeVisible();

  if (errors.length) {
    // Surface errors explicitly in the test output for debugging.
    console.error("Console/page errors during load:", errors);
  }
  expect(errors).toEqual([]);
});

test("tasklist header mirrors title, search, and show-done state", async ({
  page,
}) => {
  await gotoWithSnapshot(page, "/?resetStorage=1");

  const listSection = page.locator(
    "[data-role='lists-container'] .list-section.is-visible"
  );
  const header = listSection.locator(".tasklist-header");
  const title = header.locator(".tasklist-title");
  const listSearchInput = header.locator("input.tasklist-search-input");
  const globalSearch = globalSearchInput(page);
  const showDoneToggle = header.locator(".tasklist-show-done-toggle");

  await expect(title).toHaveText("Prototype Tasks");
  await expect(title).toHaveAttribute("tabindex", "0");
  await expect(title).toHaveAttribute("title", "Click to rename");
  const titleIconLayout = await header.evaluate((el) => {
    const titleEl = el.querySelector(".tasklist-title") as HTMLElement | null;
    const renameButton = el.querySelector(
      "[data-role='rename-list']"
    ) as HTMLElement | null;
    if (!titleEl || !renameButton) return { adjacent: false, sameRow: false };
    const titleRect = titleEl.getBoundingClientRect();
    const buttonRect = renameButton.getBoundingClientRect();
    const titleCenter = (titleRect.top + titleRect.bottom) / 2;
    const buttonCenter = (buttonRect.top + buttonRect.bottom) / 2;
    return {
      adjacent:
        buttonRect.left >= titleRect.right && buttonRect.left - titleRect.right < 16,
      sameRow: Math.abs(titleCenter - buttonCenter) < 12,
    };
  });
  expect(titleIconLayout).toEqual({ adjacent: true, sameRow: true });
  await expect(listSearchInput).toHaveCount(0);
  await expect(globalSearch).toHaveValue("");
  await expect(showDoneToggle).not.toBeChecked();

  await title.click();
  await expect(title).toHaveAttribute("contenteditable", "true");
  await page.keyboard.press("Control+A");
  await page.keyboard.type("Header Rename");
  await page.keyboard.press("Enter");
  await expect(title).not.toHaveAttribute("contenteditable", "true");
  await expect(title).toHaveText("Header Rename");
  await expect(page.locator("[data-role='active-list-title']")).toHaveText(
    "Header Rename"
  );

  const allListItems = page
    .locator(
      "[data-role='lists-container'] .list-section.is-visible ol.tasklist li:not(.placeholder)"
    )
    .filter({ has: page.locator(".text") });
  const firstItem = allListItems.first();
  const firstToggle = firstItem.locator("input.done-toggle");
  await firstToggle.check();
  await expect(firstItem).toBeHidden();

  await showDoneToggle.check();
  await expect(firstItem).toBeVisible();

  await globalSearch.evaluate((el, value) => {
    const input = el as HTMLInputElement;
    input.value = value;
    input.dispatchEvent(new Event("input", { bubbles: true }));
  }, "umbrella");
  const visibleTasks = page.locator(listItemsSelector);
  await expect(visibleTasks).toHaveCount(1);
  await expect(visibleTasks.first().locator(".text")).toContainText("umbrella");
});

test("a search survives a change that arrives while it is typed", async ({
  page,
}) => {
  await gotoWithSnapshot(page, "/?resetStorage=1");
  const tasks = page.locator(listItemsSelector);
  await expect(tasks).not.toHaveCount(1);

  // Both at once, so the change is drawn before the search is applied.
  await globalSearchInput(page).evaluate((el) => {
    const input = el as HTMLInputElement;
    input.value = "umbrella";
    input.dispatchEvent(new Event("input", { bubbles: true }));
    document
      .querySelector<HTMLInputElement>(".list-section.is-visible input.done-toggle")
      ?.click();
  });
  await expect(tasks).toHaveCount(1);
  await expect(tasks.first().locator(".text")).toContainText("umbrella");
  await expect(globalSearchInput(page)).toHaveValue("umbrella");
});

test("Escape cancels a search that is not applied yet", async ({ page }) => {
  await page.clock.install();
  await gotoWithSnapshot(page, "/?resetStorage=1");
  const tasks = page.locator(listItemsSelector);
  const count = await tasks.count();
  expect(count).toBeGreaterThan(1);

  await globalSearchInput(page).evaluate((el) => {
    const input = el as HTMLInputElement;
    input.value = "umbrella";
    input.dispatchEvent(new Event("input", { bubbles: true }));
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
  });
  await page.clock.runFor(1000);
  await expect(globalSearchInput(page)).toHaveValue("");
  await expect(tasks).toHaveCount(count);
  expect(page.url()).not.toContain("umbrella");
});

test("adding a task cancels a search that is not applied yet", async ({ page }) => {
  await page.clock.install();
  await gotoWithSnapshot(page, "/?resetStorage=1");
  const tasks = page.locator(listItemsSelector);
  const count = await tasks.count();
  expect(count).toBeGreaterThan(1);

  // Both at once: once the search is applied, "Add task" is gone.
  await globalSearchInput(page).evaluate((el) => {
    const input = el as HTMLInputElement;
    input.value = "umbrella";
    input.dispatchEvent(new Event("input", { bubbles: true }));
    document
      .querySelector<HTMLButtonElement>(".list-section.is-visible [data-role='tasklist-add']")
      ?.click();
  });
  await page.clock.runFor(1000);
  await expect(globalSearchInput(page)).toHaveValue("");
  await expect(tasks).toHaveCount(count + 1);
  expect(page.url()).not.toContain("umbrella");
});

test("sidebar keeps lists visible and collapses options by default", async ({
  page,
}) => {
  for (const viewport of [
    { width: 1280, height: 800 },
    { width: 390, height: 844 },
  ]) {
    await page.setViewportSize(viewport);
    await gotoWithSnapshot(page, "/?resetStorage=1");
    // Narrow screens fold the sidebar behind the list title, and the search
    // behind the search button.
    if (viewport.width < 640) {
      await expect(page.locator(".lists-sidebar")).toBeHidden();
      await openListsPanel(page);
      await expect(globalSearchInput(page)).toBeHidden();
      await expect(page.locator("[data-role='search-toggle']:visible")).toBeVisible();
    } else {
      await expect(globalSearchInput(page)).toBeVisible();
    }
    await expect(
      page.locator(".sidebar-list-button").filter({ hasText: "Prototype Tasks" })
    ).toBeVisible();

    const options = page.locator(".sidebar-actions-disclosure");
    await expect(options).not.toHaveAttribute("open", "");
    await expect(page.getByRole("button", { name: "Add list" })).toBeHidden();
    const optionsLayout = await page.locator(".lists-sidebar").evaluate((el) => {
      const lists = el.querySelector(".sidebar-lists") as HTMLElement | null;
      const optionsEl = el.querySelector(
        ".sidebar-actions-disclosure"
      ) as HTMLElement | null;
      if (!lists || !optionsEl) return { belowLists: false, closeToLists: false };
      const listsRect = lists.getBoundingClientRect();
      const optionsRect = optionsEl.getBoundingClientRect();
      const gap = optionsRect.top - listsRect.bottom;
      return {
        belowLists: gap >= 0,
        closeToLists: gap < 32,
      };
    });
    expect(optionsLayout).toEqual({ belowLists: true, closeToLists: true });

    await page.getByText("Options").click();
    await expect(options).toHaveAttribute("open", "");
    await expect(page.getByRole("button", { name: "Add list" })).toBeVisible();
    const versions = page.locator("[data-role='app-versions']");
    await expect(versions).toBeVisible();
    await expect(versions).toContainText("Service");
    await expect(versions).toContainText("Client");
    // The service version is fetched lazily when the disclosure opens; wait for
    // the placeholder to be replaced by a real value.
    await expect(versions).not.toContainText("unknown");
  }
});

test.describe("lists panel on narrow screens", () => {
  const switcher = (page: Page) => page.locator("[data-role='lists-switcher']:visible");
  const sidebar = (page: Page) => page.locator(".lists-sidebar");
  const activeTitle = (page: Page) =>
    page.locator(".list-section.is-active .tasklist-title");

  test.beforeEach(async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await gotoWithSnapshot(page, "/?resetStorage=1");
  });

  test("the list title opens the lists and picking one closes them", async ({
    page,
  }) => {
    await expect(switcher(page)).toHaveText("Prototype Tasks");
    await expect(switcher(page)).toHaveAttribute("aria-expanded", "false");
    await expect(sidebar(page)).toBeHidden();

    await switcher(page).click();
    await expect(switcher(page)).toHaveAttribute("aria-expanded", "true");
    await expect(sidebar(page)).toBeVisible();
    // The panel hangs below the header holding the switcher.
    const header = await switcher(page).evaluate(
      (el) => el.closest(".tasklist-header")?.getBoundingClientRect().bottom ?? -1
    );
    const panel = await sidebar(page).boundingBox();
    expect(panel && Math.abs(panel.y - header) < 2).toBe(true);

    await page.locator(".sidebar-list-button").filter({ hasText: "Weekend Projects" }).click();
    await expect(sidebar(page)).toBeHidden();
    await expect(switcher(page)).toHaveText("Weekend Projects");
    await expect(switcher(page)).toHaveAttribute("aria-expanded", "false");
  });

  test("escape and a tap outside close the lists", async ({ page }) => {
    await openListsPanel(page);
    await page.keyboard.press("Escape");
    await expect(sidebar(page)).toBeHidden();
    await expect(switcher(page)).toBeFocused();

    await openListsPanel(page);
    await page.locator("[data-role='lists-panel-backdrop']").click({ position: { x: 200, y: 820 } });
    await expect(sidebar(page)).toBeHidden();

    await openListsPanel(page);
    await switcher(page).click();
    await expect(sidebar(page)).toBeHidden();
  });

  test("the header stays at the top while tasks scroll", async ({ page }) => {
    const header = page.locator(".list-section.is-active .tasklist-header");
    await expect(header).toHaveCSS("box-shadow", "none");
    await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
    const box = await switcher(page).boundingBox();
    expect(box && box.y >= 0 && box.y < 20).toBe(true);
    // Tasks scrolled under it: the header, and an open search row, show a shadow.
    await expect(header).not.toHaveCSS("box-shadow", "none");
    await page.locator("[data-role='search-toggle']:visible").click();
    await expect(sidebar(page)).not.toHaveCSS("box-shadow", "none");

    await page.evaluate(() => window.scrollTo(0, 0));
    await expect(header).toHaveCSS("box-shadow", "none");
    await expect(sidebar(page)).toHaveCSS("box-shadow", "none");
  });

  test("the search button opens the search row under the header", async ({ page }) => {
    const searchButton = page.locator("[data-role='search-toggle']:visible");
    await openListsPanel(page);
    // The lists panel holds the lists and options, not the search.
    await expect(globalSearchInput(page)).toBeHidden();
    await page.keyboard.press("Escape");

    await expect(searchButton).toHaveAttribute("aria-expanded", "false");
    await searchButton.click();
    await expect(searchButton).toHaveAttribute("aria-expanded", "true");
    await expect(globalSearchInput(page)).toBeFocused();
    // The row hangs below the header, and the tasks start below the row.
    const header = await page
      .locator(".list-section.is-active .tasklist-header")
      .boundingBox();
    const row = await globalSearchInput(page).boundingBox();
    const firstTask = await page.locator(listItemsSelector).first().boundingBox();
    expect(header && row && row.y > header.y + header.height).toBe(true);
    expect(row && firstTask && firstTask.y > row.y + row.height).toBe(true);

    await page.keyboard.press("Escape");
    await expect(globalSearchInput(page)).toBeHidden();
    await expect(searchButton).toBeFocused();
    await expect(searchButton).toHaveAttribute("aria-expanded", "false");
  });

  test("a search keeps the row open and shows in the header", async ({ page }) => {
    const searchButton = page.locator("[data-role='search-toggle']:visible");
    await searchButton.click();
    await globalSearchInput(page).fill("umbrella");
    await expect(switcher(page)).toHaveText('Search: "umbrella"');
    await expect(globalSearchInput(page)).toBeVisible();

    // The lists open below the search row.
    await switcher(page).click();
    await expect(page.locator(".sidebar-list-button").first()).toBeVisible();
    await expect(globalSearchInput(page)).toHaveValue("umbrella");
    await page.keyboard.press("Escape");
    await expect(page.locator(".sidebar-list-button").first()).toBeHidden();
    await expect(globalSearchInput(page)).toBeVisible();

    // Closing the row ends the search.
    await searchButton.click();
    await expect(globalSearchInput(page)).toBeHidden();
    await expect(page.locator("[data-role='global-search']")).toHaveValue("");
    await expect(switcher(page)).toHaveText("Prototype Tasks");
  });

  test("escape in the search row clears the search and closes the row", async ({
    page,
  }) => {
    const searchButton = page.locator("[data-role='search-toggle']:visible");
    await searchButton.click();
    await globalSearchInput(page).fill("umbrella");
    await expect(switcher(page)).toHaveText('Search: "umbrella"');
    await globalSearchInput(page).press("Escape");
    await expect(globalSearchInput(page)).toBeHidden();
    await expect(switcher(page)).toHaveText("Prototype Tasks");
    await expect(page.locator("[data-role='search-toggle']:visible")).toBeFocused();
  });

  test("the pencil renames the list; the title does not", async ({ page }) => {
    await switcher(page).click();
    await expect(activeTitle(page)).not.toHaveAttribute("contenteditable", "true");
    await page.keyboard.press("Escape");

    await page.locator("[data-role='rename-list']:visible").click();
    await expect(activeTitle(page)).toHaveAttribute("contenteditable", "true");
    await expect(activeTitle(page)).toBeFocused();
    await page.keyboard.press("Control+A");
    await page.keyboard.type("Renamed on the go");
    await page.keyboard.press("Enter");
    await expect(activeTitle(page)).not.toHaveAttribute("contenteditable", "true");
    await expect(switcher(page)).toHaveText("Renamed on the go");
  });
});

test("undo/redo shortcuts revert task insertions", async ({ page }) => {
  await gotoWithSnapshot(page, "/?resetStorage=1");
  await expect(page.locator("[data-role='active-list-title']")).toHaveText(
    "Prototype Tasks"
  );

  const initialCount = await page.locator(listItemsSelector).count();
  await addBlankTask(page);
  await expect(page.locator(listItemsSelector)).toHaveCount(initialCount + 1);
  // The task shows before the repository has saved it and recorded the undo
  // step, so wait for the step instead of reading it once.
  await expect
    .poll(() =>
      page.evaluate(
        () => (window as any).listsApp?.repository?.canUndo?.() ?? false
      )
    )
    .toBe(true);

  await page.locator(listItemsSelector).first().locator(".text").click();
  await pressUndo(page);
  await pressUndo(page);
  await expect(page.locator(listItemsSelector)).toHaveCount(initialCount);

  await pressRedo(page);
  await pressRedo(page);
  await expect(page.locator(listItemsSelector)).toHaveCount(initialCount + 1);
});

test("ctrl+z undoes ticking a task off while its checkbox has focus", async ({
  page,
}) => {
  await gotoWithSnapshot(page, "/?resetStorage=1");
  await setShowDone(page, true);
  const toggle = page.locator(listItemsSelector).first().locator(".done-toggle");
  await toggle.click();
  await expect(toggle).toBeChecked();
  await expect(toggle).toBeFocused();

  await pressUndo(page);
  await expect(toggle).not.toBeChecked();
  await pressRedo(page);
  await expect(toggle).toBeChecked();
});

test("undo/redo coalesces text edits with granular steps", async ({ page }) => {
  await gotoWithSnapshot(page, "/?resetStorage=1");
  await expect(page.locator("[data-role='active-list-title']")).toHaveText(
    "Prototype Tasks"
  );

  const itemEditor = page.locator(listItemsSelector).first().locator(".text");
  await itemEditor.click();
  await expect(itemEditor).toHaveAttribute("contenteditable", "true");
  await page.keyboard.press("Control+A");
  await page.keyboard.type("Hello world");

  await pressUndo(page);
  await expect
    .poll(() => getNormalizedText(itemEditor))
    .not.toBe("Hello world");
  const fullText = "Hello world";
  const firstUndoText = await getNormalizedText(itemEditor);
  expect(firstUndoText).not.toBe(fullText);
  for (let i = 0; i < 3; i += 1) {
    const current = await getNormalizedText(itemEditor);
    if (current === "" || current.length <= 1) break;
    await pressUndo(page);
  }

  for (let i = 0; i < 4; i += 1) {
    const current = await getNormalizedText(itemEditor);
    if (current === fullText) break;
    await pressRedo(page);
  }
  await expect
    .poll(() => getNormalizedText(itemEditor), { timeout: 2000 })
    .toBe(fullText);
});

test("undo/redo combines split edits into one step", async ({ page }) => {
  await gotoWithSnapshot(page, "/?resetStorage=1");
  await expect(page.locator("[data-role='active-list-title']")).toHaveText(
    "Prototype Tasks"
  );

  const initialCount = await page.locator(listItemsSelector).count();
  await page.getByRole("button", { name: "Add task" }).click();
  const editor = page.locator(listItemsSelector).first().locator(".text");
  await expect(editor).toHaveAttribute("contenteditable", "true");
  await page.keyboard.type("SplitUndoXYZ");
  const itemId = await getItemId(editor);
  await expect(editor).toHaveText("SplitUndoXYZ");
  await editor.click();
  await setCaretPosition(editor, 5);
  await expect.poll(() => getCaretOffset(editor)).toBe(5);
  await page.keyboard.press("Enter");

  await expect(page.locator(listItemsSelector)).toHaveCount(initialCount + 2);
  const itemEditor = page.locator(`li[data-item-id="${itemId ?? ""}"] .text`);
  await expect(itemEditor).toHaveText("Split");

  await pressUndo(page);
  await expect
    .poll(() => page.locator(listItemsSelector).count(), { timeout: 15000 })
    .toBe(initialCount + 1);
  await expect
    .poll(() => getNormalizedText(itemEditor), { timeout: 15000 })
    .toBe("SplitUndoXYZ");

  await pressRedo(page);
  await expect
    .poll(() => page.locator(listItemsSelector).count(), { timeout: 15000 })
    .toBe(initialCount + 2);
  await expect(itemEditor).toHaveText("Split");
});

test.describe("on a slow device", () => {
  // Changes are saved one at a time, and typed text keystroke by keystroke.
  // On a slow device saving lags behind the user, so a task can be split,
  // merged, moved, deleted or undone while earlier saves are still waiting.
  test.beforeEach(async ({ page, browserName }) => {
    test.skip(browserName !== "chromium", "CPU throttling uses CDP");
    await gotoWithSnapshot(page, "/?sync=0");
    const cdp = await page.context().newCDPSession(page);
    await cdp.send("Emulation.setCPUThrottlingRate", { rate: 6 });
  });

  const taskTexts = (page: Page) =>
    page.locator(listItemsSelector).locator(".text");

  // Checks what was saved by opening the list in a second tab, so the saves
  // still running in the first tab are not cut off by a reload.
  async function expectSaved(
    page: Page,
    listId: string,
    check: (texts: string[]) => void
  ) {
    const viewer = await page.context().newPage();
    await expect(async () => {
      await viewer.goto(`/?sync=0&list=${listId}`);
      await expect(taskTexts(viewer).first()).toBeVisible();
      const texts = await taskTexts(viewer).allTextContents();
      check(texts.map((t) => t.trim()));
    }).toPass({ timeout: 30_000 });
    await viewer.close();
  }

  async function expectSavedTexts(page: Page, expected: string[]) {
    await expectSaved(page, "list-prototype", (texts) =>
      expect(texts.slice(0, expected.length)).toEqual(expected)
    );
  }

  async function typeNewTask(page: Page, text: string) {
    await page.getByRole("button", { name: "Add task" }).click();
    const editor = page.locator(listItemsSelector).first().locator(".text");
    await expect(editor).toHaveAttribute("contenteditable", "true");
    await page.keyboard.type(text);
    return editor;
  }

  test("splitting a task right after typing keeps both halves", async ({
    page,
  }) => {
    const editor = await typeNewTask(page, "SplitUndoXYZ");
    await setCaretPosition(editor, 5);
    await page.keyboard.press("Enter");
    await expect(taskTexts(page).nth(1)).toHaveText("UndoXYZ");
    await page.keyboard.press("Escape");

    await expectSavedTexts(page, ["Split", "UndoXYZ"]);
  });

  test("undo right after splitting rejoins the task", async ({ page }) => {
    const initialCount = await page.locator(listItemsSelector).count();
    const editor = await typeNewTask(page, "SplitUndoXYZ");
    await setCaretPosition(editor, 5);
    await page.keyboard.press("Enter");
    await expect(page.locator(listItemsSelector)).toHaveCount(initialCount + 2);

    await pressUndo(page);
    await expect(page.locator(listItemsSelector)).toHaveCount(initialCount + 1, {
      timeout: 15_000,
    });
    await expect(taskTexts(page).nth(0)).toHaveText("SplitUndoXYZ");
  });

  test("merging a task right after typing keeps the joined text", async ({
    page,
  }) => {
    const editor = await typeNewTask(page, "Alpha");
    await page.keyboard.press("Enter");
    await page.keyboard.type("Beta");
    await page.keyboard.press("Home");
    await page.keyboard.press("Backspace");
    await expect(editor).toHaveText("AlphaBeta");
    await page.keyboard.press("Escape");

    const secondTask = await page.locator(listItemsSelector).nth(1).locator(".text").textContent();
    await expectSavedTexts(page, ["AlphaBeta", secondTask?.trim() ?? ""]);
  });

  test("moving a task right after typing keeps its full text", async ({
    page,
  }) => {
    await typeNewTask(page, "Move me right away");
    await page.keyboard.press("Control+Alt+M");
    await page
      .locator(".move-dialog-option")
      .filter({ hasText: "Weekend Projects" })
      .click();
    await expect(page.locator(".move-dialog-content")).toBeHidden();

    await expectSaved(page, "list-weekend", (texts) =>
      expect(texts[0]).toBe("Move me right away")
    );
    await expectSaved(page, "list-prototype", (texts) =>
      expect(texts.filter((t) => t.startsWith("Move me"))).toEqual([])
    );
  });

  test("deleting a task right after typing keeps it deleted", async ({
    page,
  }) => {
    const initialCount = await page.locator(listItemsSelector).count();
    await typeNewTask(page, "Gone in a moment");
    await page.keyboard.press("Control+Shift+Backspace");
    await expect(page.locator(listItemsSelector)).toHaveCount(initialCount);

    await expectSaved(page, "list-prototype", (texts) => {
      expect(texts).toHaveLength(initialCount);
      expect(texts.filter((t) => t.startsWith("Gone"))).toEqual([]);
    });
  });

  test("undoing a delete right after typing restores the full text", async ({
    page,
  }) => {
    const initialCount = await page.locator(listItemsSelector).count();
    await typeNewTask(page, "Bring me back");
    await page.keyboard.press("Control+Shift+Backspace");
    await expect(page.locator(listItemsSelector)).toHaveCount(initialCount);

    await pressUndo(page);
    await expect(page.locator(listItemsSelector)).toHaveCount(initialCount + 1, {
      timeout: 15_000,
    });
    await expect(taskTexts(page).first()).toHaveText("Bring me back");
    await expectSavedTexts(page, ["Bring me back"]);
  });

  test("undo right after ticking a task off reverts that tick", async ({
    page,
  }) => {
    const items = page.locator(listItemsSelector);
    const initialCount = await items.count();
    // An earlier, fully saved step that a wrong undo would revert instead.
    await items.nth(5).locator(".done-toggle").click();
    await expect(items).toHaveCount(initialCount - 1);
    const earlierStepSaved = items.nth(5);
    await expectSaved(page, "list-prototype", (texts) =>
      expect(texts).toHaveLength(initialCount - 1)
    );

    const firstText = (await items.first().locator(".text").textContent())?.trim();
    await items.first().locator(".done-toggle").click();
    await pressUndo(page);

    await expect(items).toHaveCount(initialCount - 1, { timeout: 15_000 });
    await expect(items.first().locator(".text")).toHaveText(firstText ?? "");
    await expect(earlierStepSaved.locator(".done-toggle")).not.toBeChecked();
    await expectSaved(page, "list-prototype", (texts) => {
      expect(texts).toHaveLength(initialCount - 1);
      expect(texts[0]).toBe(firstText);
    });
  });

  test("a deleted task does not come back while earlier saves finish", async ({
    page,
  }) => {
    const items = page.locator(listItemsSelector);
    // B: an empty task that will be deleted.
    await page.getByRole("button", { name: "Add task" }).click();
    const emptyTask = items.first();
    const emptyId = await emptyTask.getAttribute("data-item-id");
    await page.keyboard.press("Escape");
    // A: typed right before, so its keystroke saves are still queued.
    await typeNewTask(page, "Typed just before the delete");
    await page.keyboard.press("Escape");

    await page.evaluate((id) => {
      const w = window as unknown as { __reappeared: boolean };
      w.__reappeared = false;
      let removed = false;
      new MutationObserver(() => {
        const present = Boolean(document.querySelector(`li[data-item-id="${id}"]`));
        if (!present) removed = true;
        if (removed && present) w.__reappeared = true;
      }).observe(document.body, { childList: true, subtree: true });
    }, emptyId);

    const countBefore = await items.count();
    const emptyText = page.locator(`li[data-item-id="${emptyId}"] .text`);
    await emptyText.click();
    await expect(emptyText).toHaveAttribute("contenteditable", "true");
    await page.keyboard.press("Backspace");
    await expect(items).toHaveCount(countBefore - 1);

    await expectSavedTexts(page, ["Typed just before the delete"]);
    expect(
      await page.evaluate(
        () => (window as unknown as { __reappeared: boolean }).__reappeared
      )
    ).toBe(false);
    await expect(items).toHaveCount(countBefore - 1);
  });

  // Each saved list change makes the repository announce its lists, while
  // later changes may still wait to be saved. What the sidebar shows must not
  // go back to what was there before them.

  /** Records the lists the sidebar shows, as "id name", each time they change. */
  async function recordSidebar(page: Page) {
    await page.evaluate(() => {
      const list = document.querySelector("[data-role='sidebar-list']")!;
      const read = () =>
        [...list.querySelectorAll<HTMLElement>("li[data-item-id]")].map(
          (li) => `${li.dataset.itemId} ${li.querySelector(".sidebar-list-label")?.textContent ?? ""}`
        );
      const shown = [read()];
      (window as unknown as { sidebarShown: string[][] }).sidebarShown = shown;
      new MutationObserver(() => {
        const next = read();
        if (next.join("|") !== shown[shown.length - 1].join("|")) shown.push(next);
      }).observe(list, { subtree: true, childList: true, characterData: true });
    });
    return () =>
      page.evaluate(
        () => (window as unknown as { sidebarShown: string[][] }).sidebarShown
      );
  }

  /** Waits until the repository has saved the lists in this order. */
  async function expectSavedOrder(page: Page, ids: string[]) {
    await expect
      .poll(
        () =>
          page.evaluate(() =>
            (window as any).listsApp.repository
              .getRegistrySnapshot()
              .map((entry: { id: string }) => entry.id)
          ),
        { timeout: 30_000 }
      )
      .toEqual(ids);
  }

  /** The step of `steps` each shown state is at; a step back is an older state. */
  const progress = (shown: string[][], steps: string[][]) =>
    shown.map((state) => steps.findIndex((step) => step.join("|") === state.join("|")));

  async function renameActiveList(page: Page, text: string) {
    const title = page.locator(".tasklist-title").first();
    await title.click();
    await expect(title).toHaveAttribute("contenteditable", "true");
    await page.keyboard.press("ControlOrMeta+A");
    await page.keyboard.type(text);
    await page.keyboard.press("Enter");
  }

  async function dragList(page: Page, from: number, to: number) {
    const items = page.locator("[data-role='sidebar-list'] li");
    await dragHandleToTarget(items.nth(from).locator(".sidebar-list-handle"), items.nth(to), {
      targetPosition: { x: 10, y: 2 },
    });
  }

  test("the sidebar never shows an older name of a list being renamed", async ({
    page,
  }) => {
    const shown = await recordSidebar(page);
    await renameActiveList(page, "Groceries");
    await expect
      .poll(() =>
        page.evaluate(
          () => (window as any).listsApp.repository.getListState("list-prototype").title
        ),
        { timeout: 30_000 }
      )
      .toBe("Groceries");
    await expect.poll(() => getSidebarListNames(page)).toEqual([
      "Groceries",
      "Weekend Projects",
      "Work Follow-ups",
    ]);

    const names = ["Prototype Tasks", ..."Groceries".split("").map((_, i) => "Groceries".slice(0, i + 1))];
    const steps = names.map((name) => [
      `list-prototype ${name}`,
      "list-weekend Weekend Projects",
      "list-work Work Follow-ups",
    ]);
    const at = progress(await shown(), steps);
    expect(at).not.toContain(-1);
    expect(at).toEqual([...at].sort((a, b) => a - b));
  });

  test("a list dragged in the sidebar right after a rename keeps its place", async ({
    page,
  }) => {
    await renameActiveList(page, "Groceries");
    const shown = await recordSidebar(page);
    await dragList(page, 2, 0);
    await expect.poll(() => getSidebarListNames(page)).toEqual([
      "Work Follow-ups",
      "Groceries",
      "Weekend Projects",
    ]);
    await expectSavedOrder(page, ["list-work", "list-prototype", "list-weekend"]);

    const ids = (await shown()).map((state) => state.map((entry) => entry.split(" ")[0]));
    const at = progress(ids, [
      ["list-prototype", "list-weekend", "list-work"],
      ["list-work", "list-prototype", "list-weekend"],
    ]);
    expect(at).not.toContain(-1);
    expect(at).toEqual([...at].sort((a, b) => a - b));
  });

  test("a list dragged right after another drag goes where it was dropped", async ({
    page,
  }) => {
    await dragList(page, 2, 0);
    await expect.poll(() => getSidebarListNames(page)).toEqual([
      "Work Follow-ups",
      "Prototype Tasks",
      "Weekend Projects",
    ]);
    await dragList(page, 2, 0);
    await expect.poll(() => getSidebarListNames(page)).toEqual([
      "Weekend Projects",
      "Work Follow-ups",
      "Prototype Tasks",
    ]);
    await expectSavedOrder(page, ["list-weekend", "list-work", "list-prototype"]);
  });
});

test("undo merge after split keeps distinct tasks below", async ({ page }) => {
  await gotoWithSnapshot(page, "/?resetStorage=1");
  page.once("dialog", async (dialog) => {
    await dialog.accept("Undo Merge List");
  });
  await openSidebarOptions(page);
  await page.getByRole("button", { name: "Add list" }).click();
  await expect(page.locator("[data-role='active-list-title']")).toHaveText(
    "Undo Merge List"
  );

  const firstTaskText = "AlphaBeta";
  const secondTaskText = "Task Two";
  const thirdTaskText = "Task Three";
  await addTask(page, thirdTaskText);
  await addTask(page, secondTaskText);
  await addTask(page, firstTaskText);

  const firstEditor = page.locator(listItemsSelector).first().locator(".text");
  await firstEditor.click();
  await expect(firstEditor).toHaveAttribute("contenteditable", "true");
  await setCaretPosition(firstEditor, "Alpha".length);
  await page.keyboard.press("Enter");

  const splitEditor = page
    .locator(listItemsSelector)
    .filter({ hasText: "Beta" })
    .first()
    .locator(".text");
  await expect(splitEditor).toHaveText("Beta");
  await splitEditor.click();
  await setCaretPosition(splitEditor, "Beta".length);
  await page.keyboard.press("Enter");
  await page.keyboard.type("New Task");

  await expect(page.locator(listItemsSelector)).toHaveCount(5);

  let remaining = 10;
  while (remaining > 0) {
    await pressUndo(page);
    await page.waitForTimeout(50);
    const count = await page.locator(listItemsSelector).count();
    if (count === 3) {
      break;
    }
    remaining -= 1;
  }
  await expect(page.locator(listItemsSelector)).toHaveCount(3);

  const secondText = await getNormalizedText(
    page.locator(listItemsSelector).nth(1).locator(".text")
  );
  const thirdText = await getNormalizedText(
    page.locator(listItemsSelector).nth(2).locator(".text")
  );
  expect([secondText, thirdText]).toEqual([secondTaskText, thirdTaskText]);
});

test("undo/redo walks through text edits and task insertions", async ({
  page,
}) => {
  await gotoWithSnapshot(page, "/?resetStorage=1");
  await expect(page.locator("[data-role='active-list-title']")).toHaveText(
    "Prototype Tasks"
  );

  const initialCount = await page.locator(listItemsSelector).count();
  await page.getByRole("button", { name: "Add task" }).click();
  const editor = page.locator(listItemsSelector).first().locator(".text");
  await expect(editor).toHaveAttribute("contenteditable", "true");
  await page.keyboard.type("Hello");
  const itemId = await getItemId(editor);
  await page.keyboard.press("Escape");

  await expect(page.locator(listItemsSelector)).toHaveCount(initialCount + 1);
  const itemEditor = page.locator(`li[data-item-id="${itemId ?? ""}"] .text`);

  await pressUndo(page);
  await expect
    .poll(() => getNormalizedText(itemEditor), { timeout: 15000 })
    .toBe("");
  await pressUndo(page);
  await expect
    .poll(() => page.locator(listItemsSelector).count(), { timeout: 15000 })
    .toBe(initialCount);

  await pressRedo(page);
  await expect
    .poll(() => page.locator(listItemsSelector).count(), { timeout: 15000 })
    .toBe(initialCount + 1);
  await pressRedo(page);
  await expect
    .poll(() => getNormalizedText(itemEditor), { timeout: 15000 })
    .toBe("Hello");
});

test("adding a list appends it after the existing lists", async ({ page }) => {
  await gotoWithSnapshot(page, "/?resetStorage=1");

  const listItems = page.locator("[data-role='sidebar-list'] li");
  await expect(listItems).toHaveCount(3);
  await expect.poll(async () => getSidebarListNames(page)).toEqual([
    "Prototype Tasks",
    "Weekend Projects",
    "Work Follow-ups",
  ]);

  page.once("dialog", async (dialog) => {
    await dialog.accept("Added List");
  });
  await openSidebarOptions(page);
  await page.getByRole("button", { name: "Add list" }).click();
  await expect(page.locator("[data-role='active-list-title']")).toHaveText(
    "Added List"
  );

  await expect.poll(async () => getSidebarListNames(page)).toEqual([
    "Prototype Tasks",
    "Weekend Projects",
    "Work Follow-ups",
    "Added List",
  ]);
});

test("sidebar list order updates after drag reorder", async ({ page }) => {
  await gotoWithSnapshot(page, "/?resetStorage=1");

  const listItems = page.locator("[data-role='sidebar-list'] li");
  await expect(listItems).toHaveCount(3);

  await expect.poll(async () => getSidebarListNames(page)).toEqual([
    "Prototype Tasks",
    "Weekend Projects",
    "Work Follow-ups",
  ]);

  const sourceHandle = listItems.nth(2).locator(".sidebar-list-handle");
  const targetItem = listItems.nth(0);
  const sourceId = await sourceHandle.evaluate(
    (el) => (el.closest("li") as HTMLElement | null)?.dataset?.itemId ?? null
  );
  expect(sourceId).toBe("list-work");
  await dragHandleToTarget(sourceHandle, targetItem, {
    targetPosition: { x: 10, y: 2 },
  });
  // Compare against the intended order rather than a snapshot taken right
  // after the drag: on a slow machine the drop may not have settled yet.
  const reordered = ["Work Follow-ups", "Prototype Tasks", "Weekend Projects"];
  await expect.poll(async () => getSidebarListNames(page)).toEqual(reordered);

  // A sidebar refresh (here from a list's item count changing) keeps the order.
  await page.evaluate(() => {
    const list = document.querySelector("a4-tasklist");
    if (!list) return;
    list.dispatchEvent(
      new CustomEvent("itemcountchange", { detail: { total: 99 } })
    );
  });
  await expect.poll(async () => getSidebarListNames(page)).toEqual(reordered);
});

test("sidebar drag can move a middle list to the top", async ({ page }) => {
  await gotoWithSnapshot(page, "/?resetStorage=1");

  const listItems = page.locator("[data-role='sidebar-list'] li");
  await expect(listItems).toHaveCount(3);

  await expect.poll(async () => getSidebarListNames(page)).toEqual([
    "Prototype Tasks",
    "Weekend Projects",
    "Work Follow-ups",
  ]);

  const sourceHandle = listItems.nth(1).locator(".sidebar-list-handle");
  const targetItem = listItems.nth(0);
  await dragHandleToTarget(sourceHandle, targetItem, {
    targetPosition: { x: 10, y: 2 },
  });

  await expect.poll(async () => getSidebarListNames(page)).toEqual([
    "Weekend Projects",
    "Prototype Tasks",
    "Work Follow-ups",
  ]);
});

test("sidebar drag to top works even when pointer is above first item", async ({
  page,
}) => {
  await gotoWithSnapshot(page, "/?resetStorage=1");

  const listItems = page.locator("[data-role='sidebar-list'] li");
  await expect(listItems).toHaveCount(3);
  await expect.poll(async () => getSidebarListNames(page)).toEqual([
    "Prototype Tasks",
    "Weekend Projects",
    "Work Follow-ups",
  ]);

  const listEl = page.locator("[data-role='sidebar-list']");
  const sourceHandle = listItems.nth(1).locator(".sidebar-list-handle");
  await dragHandleToTarget(sourceHandle, listEl, {
    targetPosition: { x: 10, y: 2 },
  });

  await expect.poll(async () => getSidebarListNames(page)).toEqual([
    "Weekend Projects",
    "Prototype Tasks",
    "Work Follow-ups",
  ]);
});

test.describe("active list URL", () => {
  // These tests reload the page, so they cannot use resetStorage (it would wipe
  // the imported lists on reload). Each test gets a fresh browser context.
  const activeListTitle = (page: Page) =>
    page.locator("[data-role='active-list-title']");

  async function selectList(page: Page, name: string) {
    await page
      .locator("[data-role='sidebar-list'] .sidebar-list-button")
      .filter({ hasText: name })
      .click();
    await expect(activeListTitle(page)).toHaveText(name);
  }

  test("reloading keeps the selected list", async ({ page }) => {
    await gotoWithSnapshot(page, "/?sync=0");
    await selectList(page, "Weekend Projects");

    await page.reload();

    await expect(activeListTitle(page)).toHaveText("Weekend Projects");
    expect(new URL(page.url()).searchParams.get("sync")).toBe("0");
  });

  test("back and forward move between selected lists", async ({ page }) => {
    await gotoWithSnapshot(page, "/?sync=0");
    await selectList(page, "Weekend Projects");
    await selectList(page, "Work Follow-ups");

    await page.goBack();
    await expect(activeListTitle(page)).toHaveText("Weekend Projects");
    await page.goBack();
    await expect(activeListTitle(page)).toHaveText("Prototype Tasks");
    await page.goForward();
    await expect(activeListTitle(page)).toHaveText("Weekend Projects");
  });

  test("back after adding a list returns to the previous list", async ({
    page,
  }) => {
    await gotoWithSnapshot(page, "/?sync=0");
    await selectList(page, "Weekend Projects");

    page.once("dialog", (dialog) => dialog.accept("Added List"));
    await openSidebarOptions(page);
    await page.getByRole("button", { name: "Add list" }).click();
    await expect(activeListTitle(page)).toHaveText("Added List");

    await page.goBack();
    await expect(activeListTitle(page)).toHaveText("Weekend Projects");
    await page.goForward();
    await expect(activeListTitle(page)).toHaveText("Added List");
  });

  test("a URL for an unknown list falls back to the first list", async ({
    page,
  }) => {
    await gotoWithSnapshot(page, "/?sync=0");
    const firstListUrl = page.url();

    await page.goto("/?sync=0&list=missing-list");

    await expect(activeListTitle(page)).toHaveText("Prototype Tasks");
    await expect(page).toHaveURL(firstListUrl);
  });

  test("deleting the active list points the URL at the fallback list", async ({
    page,
  }) => {
    await gotoWithSnapshot(page, "/?sync=0");
    await selectList(page, "Weekend Projects");

    page.once("dialog", (dialog) => dialog.accept());
    await openSidebarOptions(page);
    await page.getByRole("button", { name: "Delete list" }).click();
    await expect(activeListTitle(page)).toHaveText("Work Follow-ups");

    await page.reload();
    await expect(activeListTitle(page)).toHaveText("Work Follow-ups");
  });
});

test.describe("links, tags and contexts in tasks", () => {
  const searchField = (page: Page) =>
    page.locator("[data-role='global-search']");
  const searchParam = (page: Page) =>
    new URL(page.url()).searchParams.get("q");

  async function setTaskText(page: Page, index: number, text: string) {
    const editor = page.locator(listItemsSelector).nth(index).locator(".text");
    await editor.click();
    await expect(editor).toHaveAttribute("contenteditable", "true");
    await editor.fill(text);
    await page.keyboard.press("Escape");
    await expect(editor).not.toHaveAttribute("contenteditable", "true");
    return editor;
  }

  test.beforeEach(async ({ page }) => {
    // No resetStorage: some tests reload, which would wipe the lists.
    await gotoWithSnapshot(page, "/?sync=0");
  });

  test("URLs open in a new tab without editing the task", async ({
    page,
    context,
  }) => {
    await context.route("https://example.com/**", (route) =>
      route.fulfill({ contentType: "text/html", body: "<p>Docs</p>" })
    );
    const text = await setTaskText(page, 0, "Read https://example.com/docs.");
    const link = text.getByRole("link", { name: "https://example.com/docs" });
    await expect(link).toHaveAttribute("href", "https://example.com/docs");
    await expect(link).toHaveAttribute("target", "_blank");
    await expect(link).toHaveAttribute("rel", "noopener noreferrer");

    const popupPromise = page.waitForEvent("popup");
    await link.click();
    const popup = await popupPromise;
    await expect(popup).toHaveURL("https://example.com/docs");
    await expect(text).not.toHaveAttribute("contenteditable", "true");
  });

  test("clicking tags and contexts toggles them in the search", async ({
    page,
  }) => {
    const first = await setTaskText(page, 0, "Fix bike #garage @home");
    await setTaskText(page, 1, "Sweep the #garage");
    await setTaskText(page, 2, "Mail me@example.com");
    await expect(
      page.locator(listItemsSelector).nth(2).locator("[data-search-token]")
    ).toHaveCount(0);

    await first.getByRole("button", { name: "#garage" }).click();
    await expect(searchField(page)).toHaveValue("#garage");
    expect(searchParam(page)).toBe("#garage");
    await expect(page.locator(listItemsSelector)).toHaveCount(2);
    await expect(first).not.toHaveAttribute("contenteditable", "true");

    await first.getByRole("button", { name: "@home" }).click();
    await expect(searchField(page)).toHaveValue("#garage @home");
    await expect(page.locator(listItemsSelector)).toHaveCount(1);

    await expect(first.getByRole("button", { name: "#garage" })).toHaveAttribute(
      "aria-pressed",
      "true"
    );
    await first.getByRole("button", { name: "#garage" }).click();
    await expect(searchField(page)).toHaveValue("@home");
    expect(searchParam(page)).toBe("@home");
    await expect(first.getByRole("button", { name: "#garage" })).toHaveAttribute(
      "aria-pressed",
      "false"
    );

    await first.getByRole("button", { name: "@home" }).click();
    await expect(searchField(page)).toHaveValue("");
    expect(searchParam(page)).toBeNull();
  });

  test("the search survives a reload and follows back and forward", async ({
    page,
  }) => {
    const first = await setTaskText(page, 0, "Fix bike #garage @home");
    await setTaskText(page, 1, "Sweep the #garage");
    await first.getByRole("button", { name: "#garage" }).click();
    await first.getByRole("button", { name: "@home" }).click();
    await expect(page.locator(listItemsSelector)).toHaveCount(1);

    await page.reload();
    await expect(searchField(page)).toHaveValue("#garage @home");
    await expect(page.locator(listItemsSelector)).toHaveCount(1);

    await page.goBack();
    await expect(searchField(page)).toHaveValue("#garage");
    await expect(page.locator(listItemsSelector)).toHaveCount(2);

    await page.goBack();
    await expect(searchField(page)).toHaveValue("");
    expect(searchParam(page)).toBeNull();

    await page.goForward();
    await expect(searchField(page)).toHaveValue("#garage");
  });

  test.describe("on touch screens", () => {
    test.use({ hasTouch: true });

    test("tapping a tag searches without editing the task", async ({
      page,
    }) => {
      const first = await setTaskText(page, 0, "Fix bike #garage");
      await page.setViewportSize({ width: 390, height: 844 });
      await first.getByRole("button", { name: "#garage" }).tap();
      await expect(searchField(page)).toHaveValue("#garage");
      await expect(first).not.toHaveAttribute("contenteditable", "true");
      await expect(first).not.toBeFocused();
    });
  });

  test("typing a search keeps it in the URL", async ({ page }) => {
    await searchField(page).fill("umbrella");
    await expect.poll(() => searchParam(page)).toBe("umbrella");
    await searchField(page).fill("");
    await expect.poll(() => searchParam(page)).toBeNull();
  });
});

test.describe("undo and redo controls", () => {
  const undoButton = (page: Page) =>
    page.getByRole("button", { name: "Undo", exact: true });
  const redoButton = (page: Page) =>
    page.getByRole("button", { name: "Redo", exact: true });

  async function completeFirstTask(page: Page) {
    const items = page.locator(listItemsSelector);
    const countBefore = await items.count();
    await items.first().locator(".done-toggle").click();
    await expect(items).toHaveCount(countBefore - 1);
    return countBefore;
  }

  test("sidebar buttons undo and redo the last change", async ({ page }) => {
    await gotoWithSnapshot(page, "/?resetStorage=1");
    await expect(undoButton(page)).toBeDisabled();
    await expect(redoButton(page)).toBeDisabled();
    await expect(page.locator("[data-role='mobile-toolbar']")).toBeHidden();

    const countBefore = await completeFirstTask(page);
    await expect(undoButton(page)).toBeEnabled();

    await undoButton(page).click();
    await expect(page.locator(listItemsSelector)).toHaveCount(countBefore);
    await expect(undoButton(page)).toBeDisabled();
    await expect(redoButton(page)).toBeEnabled();

    await redoButton(page).click();
    await expect(page.locator(listItemsSelector)).toHaveCount(countBefore - 1);
    await expect(redoButton(page)).toBeDisabled();
  });

  test.describe("mobile toolbar", () => {
    const toolbar = (page: Page) =>
      page.locator("[data-role='mobile-toolbar']");

    test.beforeEach(async ({ page }) => {
      await page.setViewportSize({ width: 390, height: 844 });
      await gotoWithSnapshot(page, "/?resetStorage=1");
    });

    test("replaces the list header's Add and Show done", async ({ page }) => {
      await expect(toolbar(page)).toBeVisible();
      const activeHeader = page.locator(
        "[data-role='lists-container'] .list-section.is-active .tasklist-header"
      );
      await expect(activeHeader.getByRole("button", { name: "Add task" })).toBeHidden();
      await expect(showDoneToggle(page)).toBeHidden();
      // The sidebar's copies are hidden: the toolbar holds the only ones.
      await expect(undoButton(page)).toHaveCount(1);
      await expect(toolbar(page).getByRole("button", { name: "Undo" })).toBeVisible();
    });

    test("adds a task to the active list", async ({ page }) => {
      const items = page.locator(listItemsSelector);
      const countBefore = await items.count();
      await toolbar(page).getByRole("button", { name: "Add task" }).click();
      await expect(items).toHaveCount(countBefore + 1);
      const editor = items.first().locator(".text");
      await expect(editor).toHaveAttribute("contenteditable", "true");
      await expect(editor).toBeFocused();
    });

    test("undoes and redoes changes", async ({ page }) => {
      const countBefore = await completeFirstTask(page);
      await toolbar(page).getByRole("button", { name: "Undo" }).click();
      await expect(page.locator(listItemsSelector)).toHaveCount(countBefore);
      await toolbar(page).getByRole("button", { name: "Redo" }).click();
      await expect(page.locator(listItemsSelector)).toHaveCount(countBefore - 1);
    });

    test("shows and hides done tasks of the active list", async ({ page }) => {
      const countBefore = await completeFirstTask(page);
      const showDone = toolbar(page).getByRole("switch", { name: "Show done" });
      await expect(showDone).not.toBeChecked();

      await showDone.click();
      await expect(showDone).toBeChecked();
      await expect(page.locator(listItemsSelector)).toHaveCount(countBefore);

      await openListsPanel(page);
      await page
        .locator(".sidebar-list-button")
        .filter({ hasText: "Weekend Projects" })
        .click();
      await expect(showDone).not.toBeChecked();
      await openListsPanel(page);
      await page
        .locator(".sidebar-list-button")
        .filter({ hasText: "Prototype Tasks" })
        .click();
      await expect(showDone).toBeChecked();
    });

    test("shows a shadow while tasks are hidden below it", async ({ page }) => {
      await page.evaluate(() => window.scrollTo(0, 0));
      await expect(toolbar(page)).toHaveClass(/has-content-below/);

      await page.evaluate(() =>
        window.scrollTo(0, document.documentElement.scrollHeight)
      );
      await expect(toolbar(page)).not.toHaveClass(/has-content-below/);
      // The last task scrolls clear of the toolbar.
      const lastTask = await page.locator(listItemsSelector).last().boundingBox();
      const bar = await toolbar(page).boundingBox();
      expect(lastTask && bar && lastTask.y + lastTask.height <= bar.y).toBe(true);
    });
  });
});

test.describe("saved task text", () => {
  test("a trailing space is saved as a regular space", async ({ page }) => {
    // No resetStorage: the saved text is read in a second tab.
    await gotoWithSnapshot(page, "/?sync=0");
    await page.getByRole("button", { name: "Add task" }).click();
    const newTask = page.locator(listItemsSelector).first().locator(".text");
    await expect(newTask).toBeFocused();
    await page.keyboard.type("buy ");
    await page.keyboard.press("Escape");

    await expect
      .poll(async () => {
        const viewer = await page.context().newPage();
        await viewer.goto(page.url());
        const first = viewer.locator(listItemsSelector).first().locator(".text");
        await first.waitFor();
        const codes = await first.evaluate((el) =>
          Array.from(el.textContent ?? "").map((c) => c.charCodeAt(0))
        );
        await viewer.close();
        return codes;
      })
      .toEqual([98, 117, 121, 32]);
  });
});

test.describe("tasklist flows", () => {
  test.beforeEach(async ({ page }) => {
    await gotoWithSnapshot(page, "/?resetStorage=1");
    await expect(page.locator("[data-role='active-list-title']")).toHaveText(
      "Prototype Tasks"
    );
    await expect(page.locator(listItemsSelector).first()).toBeVisible();
    await expect(page.locator(".lists-main-header")).toBeHidden();
  });

  test("tasklist flows › user can add, complete, and filter tasks", async ({
    page,
  }) => {
    await page.getByRole("button", { name: "Add task" }).click();

    const topTask = page.locator(listItemsSelector).first().locator(".text");
    await expect(topTask).toHaveAttribute("contenteditable", "true");

    await topTask.fill("Playwright smoke task");
    await page.keyboard.press("Escape");

    await expect(topTask).toHaveText("Playwright smoke task");

    const listRoot = page
      .locator(
        "[data-role='lists-container'] .list-section.is-visible ol.tasklist li"
      )
      .first();
    const checkbox = listRoot.locator("input.done-toggle");
    await checkbox.click();
    await expect(checkbox).toBeChecked();
    await expect(listRoot).toBeHidden();
    await setShowDone(page, true);
    await expect(listRoot).toBeVisible();

    const searchInput = globalSearchInput(page);
    await searchInput.fill("playwright");

    const visibleTasks = page.locator(
      "ol.tasklist li:not(.placeholder):not([hidden])"
    );
    await expect(visibleTasks).toHaveCount(1);
    await expect(visibleTasks.first().locator(".text")).toContainText(
      "Playwright smoke task"
    );
  });

  test("editing commits changes when escape is pressed", async ({ page }) => {
    const firstItem = page.locator(listItemsSelector).first().locator(".text");
    await firstItem.click();
    await expect(firstItem).toHaveAttribute("contenteditable", "true");

    await firstItem.fill("Updated task title");
    await page.keyboard.press("Escape");

    await expect(firstItem).toHaveText("Updated task title");
    await expect(firstItem).not.toHaveAttribute("contenteditable", "true");
  });

  test("pressing enter splits the current task into two", async ({ page }) => {
    await addTask(page, "SplitHere");
    const items = page.locator(listItemsSelector);
    const countBefore = await items.count();
    const firstItem = items.first().locator(".text");

    await firstItem.click();
    await setCaretPosition(firstItem, 5);
    await page.keyboard.press("Enter");

    await expect(items).toHaveCount(countBefore + 1);
    await expect(items.nth(0).locator(".text")).toHaveText("Split");
    const secondText = items.nth(1).locator(".text");
    await expect(secondText).toHaveText("Here");
    await expect(
      page.locator(".text[contenteditable='true']").filter({ hasText: "Here" })
    ).toHaveCount(1);
  });

  test("backspace at start merges the task with the previous item", async ({
    page,
  }) => {
    const itemsBefore = page.locator(listItemsSelector);
    const initialCount = await itemsBefore.count();
    const firstTextLocator = itemsBefore.nth(0).locator(".text");
    const secondTextLocator = itemsBefore.nth(1).locator(".text");

    const firstText = (await firstTextLocator.textContent())?.trim() ?? "";
    const secondText = (await secondTextLocator.textContent())?.trim() ?? "";

    await secondTextLocator.click();
    await setCaretPosition(secondTextLocator, 0);
    await page.keyboard.press("Backspace");

    const itemsAfter = page.locator(listItemsSelector);
    await expect(itemsAfter).toHaveCount(initialCount - 1);
    const mergedTextLocator = itemsAfter.nth(0).locator(".text");
    await expect(mergedTextLocator).toContainText(firstText);
    await expect(mergedTextLocator).toContainText(secondText);
  });

  test.describe("next to hidden completed tasks", () => {
    // With "Show done" off, completed tasks are in the list but hidden.
    const visibleDoneToggles = (page: Page) =>
      page.locator(`${listItemsSelector} .done-toggle:checked`);
    const editingTask = (page: Page) =>
      page.locator("[data-role='lists-container'] .text[contenteditable='true']");

    async function completeTopTasks(page: Page, count: number) {
      const items = page.locator(listItemsSelector);
      const initialCount = await items.count();
      for (let i = 0; i < count; i += 1) {
        await items.first().locator(".done-toggle").click();
        await expect(items).toHaveCount(initialCount - i - 1);
      }
    }

    test("backspace in an empty task above them stays among visible tasks", async ({
      page,
    }) => {
      await completeTopTasks(page, 2);
      const items = page.locator(listItemsSelector);
      const countBefore = await items.count();
      for (let i = 0; i < 3; i += 1) {
        await page.getByRole("button", { name: "Add task" }).first().click();
        await expect(editingTask(page)).toHaveCount(1);
        await page.keyboard.press("Escape");
      }
      await expect(items).toHaveCount(countBefore + 3);

      // The lowest new task sits right above the hidden completed tasks.
      const lowestNew = items.nth(2).locator(".text");
      await expect(lowestNew).toHaveText("");
      await lowestNew.click();
      await expect(lowestNew).toHaveAttribute("contenteditable", "true");
      await page.keyboard.press("Backspace");

      await expect(items).toHaveCount(countBefore + 2);
      await expect(visibleDoneToggles(page)).toHaveCount(0);
      await expect(editingTask(page)).toHaveCount(1);
      await expect(
        page.locator(`${listItemsSelector}:has(.text[contenteditable='true']) .done-toggle`)
      ).not.toBeChecked();
    });

    test("backspace at the start of the first visible task does not merge into them", async ({
      page,
    }) => {
      await completeTopTasks(page, 1);
      const items = page.locator(listItemsSelector);
      const countBefore = await items.count();
      const first = items.first().locator(".text");
      const firstText = (await first.textContent())?.trim() ?? "";
      await first.click();
      await setCaretPosition(first, 0);
      await page.keyboard.press("Backspace");

      await expect(items).toHaveCount(countBefore);
      await expect(items.first().locator(".text")).toHaveText(firstText);
      await expect(visibleDoneToggles(page)).toHaveCount(0);
    });

    test("backspace at the start of a task below one merges into the visible task above", async ({
      page,
    }) => {
      const items = page.locator(listItemsSelector);
      const aboveText = (await items.nth(0).locator(".text").textContent())?.trim() ?? "";
      const belowText = (await items.nth(2).locator(".text").textContent())?.trim() ?? "";
      const countBefore = await items.count();
      await items.nth(1).locator(".done-toggle").click();
      await expect(items).toHaveCount(countBefore - 1);

      const below = items.nth(1).locator(".text");
      await expect(below).toHaveText(belowText);
      await below.click();
      await setCaretPosition(below, 0);
      await page.keyboard.press("Backspace");

      await expect(items).toHaveCount(countBefore - 2);
      await expect(items.first().locator(".text")).toHaveText(aboveText + belowText);
      await expect(editingTask(page)).toHaveText(aboveText + belowText);
      await expect.poll(() => getCaretOffset(editingTask(page))).toBe(aboveText.length);
    });
  });

  test("undo after typing a second word removes only that word", async ({ page }) => {
    await page.getByRole("button", { name: "Add task" }).click();
    const newTask = page.locator(listItemsSelector).first().locator(".text");
    await expect(newTask).toBeFocused();
    await page.keyboard.type("buy milk");
    await page.keyboard.press("Escape");

    await page.getByRole("button", { name: "Undo", exact: true }).click();
    // Exact text: toHaveText would ignore a leftover space.
    await expect.poll(() => newTask.evaluate((el) => el.textContent)).toBe("buy");
  });

  test("a task emptied by deleting its text is empty and backspace removes it", async ({
    page,
  }) => {
    const items = page.locator(listItemsSelector);
    const initialCount = await items.count();
    await page.getByRole("button", { name: "Add task" }).click();
    const newTask = items.first().locator(".text");
    await expect(newTask).toHaveAttribute("contenteditable", "true");
    await page.keyboard.type("a");
    await page.keyboard.press("Backspace");
    await expect(newTask).toHaveText("");
    expect(await newTask.evaluate((el) => el.textContent)).toBe("");

    await page.keyboard.press("Backspace");
    await expect(items).toHaveCount(initialCount);
  });

  test("backspace removes an empty new task", async ({ page }) => {
    const itemsBefore = page.locator(listItemsSelector);
    const initialCount = await itemsBefore.count();

    await page.getByRole("button", { name: "Add task" }).click();
    const newTask = page.locator(listItemsSelector).first().locator(".text");
    await expect(newTask).toHaveAttribute("contenteditable", "true");
    await page.keyboard.press("Backspace");

    const itemsAfter = page.locator(listItemsSelector);
    await expect(itemsAfter).toHaveCount(initialCount);
  });

  test("ctrl+backspace deletes a word without removing the task", async ({
    page,
  }) => {
    const items = page.locator(listItemsSelector);
    const initialCount = await items.count();
    const firstText = items.nth(0).locator(".text");

    await firstText.click();
    await expect(firstText).toHaveAttribute("contenteditable", "true");
    await firstText.fill("Alpha Beta Gamma");
    await page.keyboard.press("Escape");

    await firstText.click();
    await expect(firstText).toHaveAttribute("contenteditable", "true");
    await setCaretPosition(firstText, "Alpha Beta Gamma".length);
    await page.keyboard.press("Control+Backspace");

    await expect(items).toHaveCount(initialCount);
    await expect
      .poll(() => getNormalizedText(firstText))
      .toContain("Alpha Beta");
    await expect(firstText).not.toContainText("Gamma");
  });

  test("clearing the list title and typing renames the list", async ({
    page,
  }) => {
    const title = page.locator(".tasklist-title").first();
    await title.click();
    await expect(title).toHaveAttribute("contenteditable", "true");
    await page.keyboard.press("ControlOrMeta+A");
    await page.keyboard.press("Backspace");
    await page.keyboard.type("Renamed");

    await expect(title).toBeFocused();
    await expect(title).toHaveText("Renamed");
    await page.keyboard.press("Enter");
    await expect(page.locator("[data-role='active-list-title']")).toHaveText(
      "Renamed"
    );
  });

  test.describe("list title", () => {
    const title = (page: Page) => page.locator(".tasklist-title").first();
    const listName = (page: Page) => page.locator("[data-role='active-list-title']");

    async function editTitle(page: Page, text: string) {
      await title(page).click();
      await expect(title(page)).toHaveAttribute("contenteditable", "true");
      await page.keyboard.press("ControlOrMeta+A");
      await page.keyboard.type(text);
    }

    test("a title with spaces is kept as typed", async ({ page }) => {
      await editTitle(page, "Two words and more");
      await expect(title(page)).toHaveText("Two words and more");
      await page.keyboard.press("Enter");
      await expect(listName(page)).toHaveText("Two words and more");
    });

    test("Escape brings back the title from before editing", async ({ page }) => {
      const original = (await title(page).textContent()) ?? "";
      await editTitle(page, "Changed");
      await expect(listName(page)).toHaveText("Changed");
      await page.keyboard.press("Escape");
      await expect(title(page)).not.toHaveAttribute("contenteditable", "true");
      await expect(title(page)).toHaveText(original);
      await expect(listName(page)).toHaveText(original);
    });

    test("an empty title keeps the title from before editing", async ({ page }) => {
      const original = (await title(page).textContent()) ?? "";
      await title(page).click();
      await page.keyboard.press("ControlOrMeta+A");
      await page.keyboard.press("Backspace");
      await page.keyboard.press("Enter");
      await expect(title(page)).toHaveText(original);
      await expect(listName(page)).toHaveText(original);
    });

    test("leaving the title keeps what was typed", async ({ page }) => {
      await editTitle(page, "Left behind");
      await page.locator(listItemsSelector).first().locator(".text").click();
      await expect(title(page)).not.toHaveAttribute("contenteditable", "true");
      await expect(title(page)).toHaveText("Left behind");
      await expect(listName(page)).toHaveText("Left behind");
    });
  });

  test.describe("pasting rich text", () => {
    // Content as copied from a web page: block elements, inline formatting and
    // a link, with the plain-text flavour the browser derives from it.
    const RICH_HTML =
      '<p><strong>Buy</strong> <a href="https://example.com">oat milk</a></p>' +
      '<p style="color: red">and eggs</p>';
    const RICH_PLAIN = "Buy oat milk\n\nand eggs\n";

    test.beforeEach(async ({ context, browserName }) => {
      test.skip(
        browserName !== "chromium",
        "Writing rich content to the clipboard requires Chromium permissions"
      );
      await context.grantPermissions(["clipboard-read", "clipboard-write"]);
    });

    async function pasteRichText(page: Page) {
      await page.evaluate(
        async ({ html, plain }) => {
          await navigator.clipboard.write([
            new ClipboardItem({
              "text/html": new Blob([html], { type: "text/html" }),
              "text/plain": new Blob([plain], { type: "text/plain" }),
            }),
          ]);
        },
        { html: RICH_HTML, plain: RICH_PLAIN }
      );
      await page.keyboard.press("ControlOrMeta+V");
    }

    const childElementCount = (locator: Locator) =>
      locator.evaluate((node) => node.childElementCount);

    test("pasting into a task inserts plain text on one line", async ({
      page,
    }) => {
      const items = page.locator(listItemsSelector);
      const initialCount = await items.count();
      const firstText = items.nth(0).locator(".text");

      await firstText.click();
      await expect(firstText).toHaveAttribute("contenteditable", "true");
      await firstText.fill("Shopping: ");
      await setCaretPosition(firstText, "Shopping: ".length);
      await pasteRichText(page);

      await expect(firstText).toHaveText("Shopping: Buy oat milk and eggs");
      expect(await childElementCount(firstText)).toBe(0);
      await expect(items).toHaveCount(initialCount);

      await page.keyboard.press("Escape");
      await expect(firstText).toHaveText("Shopping: Buy oat milk and eggs");
      await expect(firstText.locator("a, strong, p")).toHaveCount(0);
    });

    test("pasting into the list title inserts plain text", async ({ page }) => {
      const title = page.locator(".tasklist-title").first();
      await title.click();
      await expect(title).toHaveAttribute("contenteditable", "true");
      await page.keyboard.press("ControlOrMeta+A");
      await pasteRichText(page);

      await expect(title).toHaveText("Buy oat milk and eggs");
      expect(await childElementCount(title)).toBe(0);
      await page.keyboard.press("Enter");
      await expect(page.locator("[data-role='active-list-title']")).toHaveText(
        "Buy oat milk and eggs"
      );
    });

    test("markup inserted without a paste event is flattened", async ({
      page,
    }) => {
      // Covers rich content arriving by other routes, such as drag and drop.
      const firstText = page.locator(listItemsSelector).nth(0).locator(".text");
      await firstText.click();
      await firstText.fill("Start ");
      await setCaretPosition(firstText, "Start ".length);
      // The page may not turn strings into markup, so the nodes are made here.
      await page.evaluate(() => {
        const bold = document.createElement("b");
        bold.textContent = "bold";
        const next = document.createElement("div");
        next.textContent = "next";
        const range = window.getSelection()!.getRangeAt(0);
        const content = document.createDocumentFragment();
        content.append(bold, next);
        range.insertNode(content);
        // As after a drop, the caret is at the end of the inserted text.
        range.selectNodeContents(next);
        range.collapse(false);
        document.activeElement!.dispatchEvent(
          new InputEvent("input", { bubbles: true, inputType: "insertFromDrop" })
        );
      });

      await expect(firstText).toHaveText("Start bold next");
      expect(await childElementCount(firstText)).toBe(0);
      await page.keyboard.type("!");
      await expect(firstText).toHaveText("Start bold next!");
    });
  });

  test("ctrl+shift+backspace removes the current task", async ({ page }) => {
    const itemsBefore = page.locator(listItemsSelector);
    const initialCount = await itemsBefore.count();
    const firstText = itemsBefore.nth(0).locator(".text");

    await firstText.click();
    await expect(firstText).toHaveAttribute("contenteditable", "true");
    await page.keyboard.press("Control+Shift+Backspace");

    const itemsAfter = page.locator(listItemsSelector);
    await expect(itemsAfter).toHaveCount(initialCount - 1);
  });

  test("arrow keys move between tasks while editing", async ({ page }) => {
    const items = page.locator(listItemsSelector);
    const firstText = items.nth(0).locator(".text");
    const secondText = items.nth(1).locator(".text");

    await firstText.click();
    await expect(firstText).toHaveAttribute("contenteditable", "true");
    await firstText.fill("First column retention");
    await page.keyboard.press("Escape");

    await secondText.click();
    await expect(secondText).toHaveAttribute("contenteditable", "true");
    await secondText.fill("Second column retention");
    await page.keyboard.press("Escape");

    await firstText.click();
    await expect(firstText).toHaveAttribute("contenteditable", "true");
    const targetOffset = 6;
    await setCaretPosition(firstText, targetOffset);
    await page.keyboard.press("ArrowDown");

    await expect(firstText).not.toHaveAttribute("contenteditable", "true");
    await expect(secondText).toHaveAttribute("contenteditable", "true");

    const caretInSecond = await getCaretOffset(secondText);
    expect(caretInSecond).not.toBeNull();
    expect(caretInSecond).toBe(targetOffset);

    await page.keyboard.press("ArrowUp");
    await expect(firstText).toHaveAttribute("contenteditable", "true");
    const caretBackInFirst = await getCaretOffset(firstText);
    expect(caretBackInFirst).toBe(targetOffset);

    await page.keyboard.press("ArrowDown");
    await expect(secondText).toHaveAttribute("contenteditable", "true");
    const caretAfterReturn = await getCaretOffset(secondText);
    expect(caretAfterReturn).toBe(targetOffset);

    const shortText = "Hi";
    await secondText.fill(shortText);
    await page.keyboard.press("Escape");

    await firstText.click();
    await expect(firstText).toHaveAttribute("contenteditable", "true");
    await setCaretPosition(firstText, targetOffset);
    await page.keyboard.press("ArrowDown");

    await expect(secondText).toHaveAttribute("contenteditable", "true");
    const caretAfterClamp = await getCaretOffset(secondText);
    expect(caretAfterClamp).toBe(shortText.length);
  });

  test("caret remains visible when editing items with @/# highlights", async ({
    page,
  }) => {
    const items = page.locator(listItemsSelector);
    const firstText = items.nth(0).locator(".text");
    const secondText = items.nth(1).locator(".text");

    await firstText.click();
    await expect(firstText).toHaveAttribute("contenteditable", "true");
    await firstText.fill("Plain item");
    await page.keyboard.press("Escape");

    const highlightedText = "Ping @alice about #launch";
    await secondText.click();
    await expect(secondText).toHaveAttribute("contenteditable", "true");
    await secondText.fill(highlightedText);
    await page.keyboard.press("Escape");

    await expect(secondText.locator(".task-token-mention")).toHaveCount(1);
    await expect(secondText.locator(".task-token-tag")).toHaveCount(1);

    await firstText.click();
    await expect(firstText).toHaveAttribute("contenteditable", "true");
    const targetOffset = 6;
    await setCaretPosition(firstText, targetOffset);
    await page.keyboard.press("ArrowDown");

    await expect(secondText).toHaveAttribute("contenteditable", "true");
    const caretAfterNavigate = await getCaretOffset(secondText);
    expect(caretAfterNavigate).not.toBeNull();

    await page.keyboard.press("Escape");
    await expect(secondText).not.toHaveAttribute("contenteditable", "true");
    await expect(secondText.locator(".task-token-mention")).toHaveCount(1);

    await secondText.click();
    await expect(secondText).toHaveAttribute("contenteditable", "true");
    const caretAfterClick = await getCaretOffset(secondText);
    expect(caretAfterClick).not.toBeNull();
  });

  test("clicking into a task shows a native caret", async ({ page }) => {
    const firstText = page.locator(listItemsSelector).first().locator(".text");
    await firstText.click({ position: { x: 80, y: 10 } });
    await expect(firstText).toHaveAttribute("contenteditable", "true");
    await expectCaretVisible(page, firstText);
  });

  test("search highlights matching tokens and clears after reset", async ({
    page,
  }) => {
    const searchInput = globalSearchInput(page);
    await searchInput.fill("bird");
    const pageHeader = page.locator(".lists-main-header");
    await expect(pageHeader).toBeVisible();

    const visible = page.locator(
      "ol.tasklist li:not(.placeholder):not([hidden])"
    );
    await expect(visible).toHaveCount(1);
    await expect(page.locator("ol.tasklist mark")).toHaveCount(1);
    await expect(page.locator("ol.tasklist mark").first()).toHaveText(/bird/i);

    await searchInput.fill("");
    await expect(page.locator("ol.tasklist mark")).toHaveCount(0);
    await expect(pageHeader).toBeHidden();

    await searchInput.fill("no-such-term");
    await expect(pageHeader).toBeVisible();
    const emptyMessages = page.locator(".tasklist-empty:not([hidden])");
    await expect(emptyMessages).toHaveCount(3);
    await expect(emptyMessages.first()).toHaveText("No matching items");
    await searchInput.fill("");
    await expect(page.locator("a4-tasklist.tasklist-no-matches")).toHaveCount(
      0
    );
    await expect(pageHeader).toBeHidden();
  });

  test("a task edited during a search shows as the search has it once editing ends", async ({
    page,
  }) => {
    await globalSearchInput(page).fill("bird");
    const id = await page
      .locator(listItemsSelector)
      .filter({ hasText: "bird feeder" })
      .getAttribute("data-item-id");
    const task = page.locator(`li[data-item-id='${id}']`);
    const text = task.locator(".text");
    await expect(task.locator("mark")).toHaveText("bird");

    // While it is edited, the task shows its plain text.
    await text.click();
    await expect(task.locator("mark")).toHaveCount(0);
    await page.keyboard.press("Escape");
    await expect(task.locator("mark")).toHaveText("bird");

    await text.click();
    await page.keyboard.press("ControlOrMeta+a");
    await page.keyboard.type("Refill the feeder");
    await expect(text).toHaveText("Refill the feeder");
    await page.keyboard.press("Escape");
    await expect(task).toBeHidden();
  });

  test("search mode hides Add/Rename and collapses no-match lists", async ({
    page,
  }) => {
    const searchInput = globalSearchInput(page);
    // "bird" only matches the Prototype Tasks list; the other two have no hits.
    await searchInput.fill("bird");

    // Add button is gone and titles are read-only for every visible list.
    await expect(
      page.locator(".list-section.is-visible [data-role='tasklist-add']")
    ).toHaveCount(0);
    await expect(
      page.locator(".list-section.is-visible .tasklist-title[tabindex]")
    ).toHaveCount(0);

    // The matching list keeps a visible Show-done switch; no-match lists
    // collapse to stubs (their controls are hidden, order unchanged).
    await expect(
      page.locator(
        ".list-section.is-visible .tasklist-show-done-toggle:visible"
      )
    ).toHaveCount(1);
    await expect(page.locator("a4-tasklist.tasklist-no-matches")).toHaveCount(
      2
    );

    // Clearing search restores Add, the title affordance, and a single
    // active list section.
    await searchInput.fill("");
    await expect(page.locator("a4-tasklist.tasklist-no-matches")).toHaveCount(
      0
    );
    await expect(
      page.locator(".list-section.is-visible [data-role='tasklist-add']")
    ).toHaveCount(1);
    await expect(
      page.locator(".list-section.is-visible .tasklist-title[tabindex='0']")
    ).toHaveCount(1);
  });

  test("long unbreakable task text wraps instead of overflowing the handle", async ({
    page,
  }) => {
    const longUrl = `https://example.com/${"a".repeat(120)}`;
    await addTask(page, longUrl);
    const firstItem = page.locator("ol.tasklist li.task-item").first();
    const overflow = await firstItem.evaluate(
      (el) => el.scrollWidth - el.clientWidth
    );
    expect(overflow).toBeLessThanOrEqual(0);
  });

  test("search matches note text", async ({ page }) => {
    await gotoWithSnapshot(page, "/?resetStorage=1");
    const uniqueText = `Note search task ${Date.now()}`;
    await addTask(page, uniqueText);
    const noteToken = `note-only-${Date.now()}`;
    await addNoteToFirstTask(page, noteToken);

    const searchInput = globalSearchInput(page);
    await searchInput.fill(noteToken);
    const matching = page
      .locator(listItemsSelector)
      .locator(".text", { hasText: uniqueText });
    await expect(matching).toBeVisible();
  });

  test("demo snapshot notes render when opened", async ({ page }) => {
    await gotoWithSnapshot(page, "/?resetStorage=1");
    const noteText = "Remember the spare key is in the planter.";
    const noteTask = page
      .locator(listItemsSelector)
      .filter({ hasText: "Check the fridge light still turns off" })
      .first();
    await expect(noteTask).toBeVisible();
    await noteTask.locator(".task-note-toggle").click();
    await expect(noteTask.locator(".task-note-input")).toHaveValue(noteText);
  });

  test("demo snapshot notes are searchable", async ({ page }) => {
    await gotoWithSnapshot(page, "/?resetStorage=1");
    const noteText = "Remember the spare key is in the planter.";
    const searchInput = globalSearchInput(page);
    await searchInput.fill(noteText);
    const matching = page
      .locator(listItemsSelector)
      .locator(".text", { hasText: "Check the fridge light still turns off" });
    await expect(matching).toBeVisible();
  });

  test("export downloads snapshot json", async ({ page }) => {
    await gotoWithSnapshot(page, "/?resetStorage=1");
    await openSidebarOptions(page);
    const [download] = await Promise.all([
      page.waitForEvent("download"),
      page.getByRole("button", { name: "Export" }).click(),
    ]);
    const targetPath = join(tmpdir(), `export-${Date.now()}.json`);
    await download.saveAs(targetPath);
    const raw = readFileSync(targetPath, "utf8");
    const parsed = JSON.parse(raw);
    expect(parsed.schema).toBe("net.aggregat4.tasklist.snapshot@v1");
    expect(parsed.data).toBeTruthy();
  });

  test("import replaces lists with snapshot data", async ({ page }) => {
    await gotoWithSnapshot(page, "/?resetStorage=1");
    const listId = "imported-list";
    const taskId = "imported-task";
    const registryState: RegistryState = {
      clock: 1,
      entries: [
        {
          id: listId,
          pos: [{ digit: 1, actor: "importer" }],
          data: { title: "Imported List" },
          deletedAt: null,
        },
      ],
    };
    const listState: ListState = {
      clock: 1,
      title: "Imported List",
      titleUpdatedAt: 1,
      entries: [
        {
          id: taskId,
          pos: [{ digit: 1, actor: "importer" }],
          data: { text: "Imported Task", done: false, note: "" },
          deletedAt: null,
        },
      ],
    };
    const snapshot = buildExportSnapshot({
      registryState,
      lists: [{ listId, state: listState }],
      exportedAt: "2026-01-27T00:00:00.000Z",
    });
    const snapshotPath = writeSnapshotFile(stringifyExportSnapshot(snapshot));

    page.once("dialog", (dialog) => dialog.accept());
    const fileInput = page.locator("[data-role='import-snapshot-input']");
    await fileInput.setInputFiles(snapshotPath);

    const importedListButton = page.locator(
      ".sidebar-list-button",
      { hasText: "Imported List" }
    );
    await expect(importedListButton).toBeVisible();
    await importedListButton.click();
    await expect(
      page.locator(listItemsSelector).locator(".text", {
        hasText: "Imported Task",
      })
    ).toBeVisible();
  });

  test("import shows error when server rejects snapshot", async ({ page }) => {
    await page.goto("/?resetStorage=1&sync=1");
    await page.waitForFunction(
      () =>
        Boolean(
          (document.querySelector("[data-role='lists-app']") as
            | { repository?: { isSyncEnabled?: () => boolean } }
            | null)?.repository?.isSyncEnabled?.()
        )
    );
    const listId = "imported-list";
    const registryState: RegistryState = {
      clock: 1,
      entries: [
        {
          id: listId,
          pos: [{ digit: 1, actor: "importer" }],
          data: { title: "Imported List" },
          deletedAt: null,
        },
      ],
    };
    const snapshot = buildExportSnapshot({
      registryState,
      lists: [{ listId, state: { clock: 0, title: "Imported List", titleUpdatedAt: 0, entries: [] } }],
      exportedAt: "2026-01-27T00:00:00.000Z",
    });
    const snapshotPath = writeSnapshotFile(stringifyExportSnapshot(snapshot));

    await page.route("**/sync/reset", (route) =>
      route.fulfill({
        status: 409,
        contentType: "application/json",
        body: JSON.stringify({ error: "datasetGenerationKey already exists" }),
      })
    );

    const dialogMessages: string[] = [];
    page.on("dialog", async (dialog) => {
      dialogMessages.push(dialog.message());
      await dialog.accept();
    });

    const fileInput = page.locator("[data-role='import-snapshot-input']");
    await fileInput.setInputFiles(snapshotPath);

    await expect
      .poll(
        () =>
          dialogMessages.find((message) =>
            message.includes("dataset generation key already exists")
          ),
        { timeout: 10000 }
      )
      .toBeTruthy();
  });

  test("note textarea allows mouse repositioning without text editing", async ({
    page,
  }) => {
    await gotoWithSnapshot(page, "/?resetStorage=1");
    const item = page.locator(listItemsSelector).first();
    // Focus the row without entering text-edit mode (keeps li draggable).
    await item.locator(".text").focus();
    await item.locator(".task-note-toggle").click();
    const noteInput = item.locator(".task-note-input");
    await expect(noteInput).toBeFocused();

    const prefix = "BBBB start marker. ";
    const suffix = " YYYY end marker.";
    await noteInput.pressSequentially(prefix, { delay: 20 });
    for (let i = 0; i < 8; i += 1) {
      await noteInput.pressSequentially(`Line ${i} has more text. `, {
        delay: 15,
      });
    }
    await noteInput.pressSequentially(suffix, { delay: 20 });
    const longNote = await noteInput.inputValue();
    await page.waitForTimeout(400);
    await noteInput.evaluate((el) => {
      const textarea = el as HTMLTextAreaElement;
      const end = textarea.value.length;
      textarea.selectionStart = end;
      textarea.selectionEnd = end;
    });
    await expect
      .poll(async () =>
        noteInput.evaluate((el) => (el as HTMLTextAreaElement).selectionStart)
      )
      .toBe(longNote.length);

    const box = await noteInput.boundingBox();
    if (!box) {
      throw new Error("note input not visible");
    }
    await page.mouse.click(box.x + 10, box.y + 10);

    await expect
      .poll(async () =>
        noteInput.evaluate((el) => (el as HTMLTextAreaElement).selectionStart)
      )
      .toBeLessThan(longNote.length / 3);

    await page.waitForTimeout(400);
    const selectionStart = await noteInput.evaluate(
      (el) => (el as HTMLTextAreaElement).selectionStart
    );
    expect(selectionStart).toBeLessThan(longNote.length / 3);
    expect(selectionStart).not.toBe(longNote.length);
  });

  test("alt+n toggles note input and returns to editing", async ({ page }) => {
    await gotoWithSnapshot(page, "/?resetStorage=1");
    const firstItem = page.locator(listItemsSelector).first();
    const textEl = firstItem.locator(".text");
    await textEl.click();
    await expect(textEl).toHaveAttribute("contenteditable", "true");

    await page.keyboard.press("Alt+N");
    const noteInput = firstItem.locator(".task-note-input");
    await expect(noteInput).toBeVisible();
    await expect(noteInput).toBeFocused();

    await page.keyboard.press("Alt+N");
    await expect(noteInput).toHaveCount(0);
    await expect(textEl).toHaveAttribute("contenteditable", "true");
    await expect(textEl).toBeFocused();
  });

  test("escape in a note closes it, keeps what was typed and focuses the task", async ({
    page,
  }) => {
    await gotoWithSnapshot(page, "/?resetStorage=1");
    const firstItem = page.locator(listItemsSelector).first();
    const textEl = firstItem.locator(".text");
    await textEl.click();
    await page.keyboard.press("Alt+N");
    const noteInput = firstItem.locator(".task-note-input");
    await expect(noteInput).toBeFocused();
    await page.keyboard.type("Typed in the note");

    await page.keyboard.press("Escape");
    await expect(noteInput).toHaveCount(0);
    await expect(textEl).toBeFocused();
    await expect(textEl).not.toHaveAttribute("contenteditable", "true");
    await firstItem.locator(".task-note-toggle").click();
    await expect(noteInput).toHaveValue("Typed in the note");
  });

  test("completed tasks stay checked after performing a search", async ({
    page,
  }) => {
    const items = page.locator(listItemsSelector);
    const checkbox = items.nth(0).locator("input.done-toggle");
    await setShowDone(page, true);
    await checkbox.check();
    await expect(checkbox).toBeChecked();

    const searchInput = globalSearchInput(page);
    await searchInput.fill("fridge");
    await searchInput.fill("");

    await expect(checkbox).toBeChecked();
  });

  test("search results align between sidebar counts and list contents", async ({
    page,
  }) => {
    const searchInput = globalSearchInput(page);
    await searchInput.fill("week");

    const visibleSections = page.locator(".list-section.is-visible");
    await expect(visibleSections).toHaveCount(3);

    const sectionStats = await visibleSections.evaluateAll((sections) =>
      sections.map((section) => ({
        listId: section.dataset.listId ?? "",
        visibleCount: section.querySelectorAll(
          "ol.tasklist li:not(.placeholder):not([hidden])"
        ).length,
      }))
    );

    for (const entry of sectionStats) {
      const expectedLabel =
        entry.visibleCount === 0
          ? "No matches"
          : entry.visibleCount === 1
          ? "1 match"
          : `${entry.visibleCount} matches`;

      const button = page.locator(
        `.sidebar-list-button[data-list-id="${entry.listId}"]`
      );
      await expect(button).toHaveCount(1);
      await expect(button.locator(".sidebar-list-count")).toHaveText(
        expectedLabel
      );
    }
  });

  test("sidebar counts show only open items", async ({ page }) => {
    const initialCount = await page.locator(listItemsSelector).count();
    expect(initialCount).toBeGreaterThan(1);

    const firstItem = page.locator(listItemsSelector).first();
    const firstText =
      (await firstItem.locator(".text").textContent())?.trim() ?? "";
    await firstItem.locator("input.done-toggle").check();

    await expect
      .poll(() => getSidebarCountForList(page, "Prototype Tasks"))
      .toBe(initialCount - 1);

    await setShowDone(page, true);
    const toggledItemCheckbox = page
      .locator("ol.tasklist li")
      .filter({ has: page.locator(".text", { hasText: firstText }) })
      .locator("input.done-toggle");
    await toggledItemCheckbox.uncheck();

    await expect
      .poll(() => getSidebarCountForList(page, "Prototype Tasks"))
      .toBe(initialCount);
  });

  test("show done toggle reveals and hides completed items", async ({
    page,
  }) => {
    const firstItem = page
      .locator(
        "[data-role='lists-container'] .list-section.is-visible ol.tasklist li"
      )
      .first();
    const firstText =
      (await firstItem.locator(".text").textContent())?.trim() ?? "";
    const checkbox = firstItem.locator("input.done-toggle");
    await checkbox.check();

    await expect(firstItem).toBeHidden();

    const toggle = await setShowDone(page, true);
    await expect(toggle).toBeChecked();
    await expect(firstItem).toBeVisible();
    if (firstText) {
      await expect(firstItem.locator(".text")).toContainText(firstText);
    }

    await setShowDone(page, false);
    await expect(firstItem).toBeHidden();
  });

  test("task action menu toggles inline controls", async ({ page }) => {
    const firstItem = page.locator(listItemsSelector).first();
    const toggle = firstItem.locator(".task-item-toggle");
    const actions = firstItem.locator(".task-item-actions");

    await expect(toggle).toHaveAttribute("aria-expanded", "false");
    await expect(actions).toHaveAttribute("aria-hidden", "true");

    await toggle.click();

    await expect(toggle).toHaveAttribute("aria-expanded", "true");
    await expect(actions).toHaveAttribute("aria-hidden", "false");
    await expect(actions.locator("button")).toHaveCount(2);
    await expect(
      actions.locator("button").filter({ hasText: "Move" })
    ).toBeVisible();
    await expect(
      actions.locator("button").filter({ hasText: "Delete" })
    ).toBeVisible();

    await toggle.click();

    await expect(toggle).toHaveAttribute("aria-expanded", "false");
    await expect(actions).toHaveAttribute("aria-hidden", "true");
  });

  test("task action menu move triggers move dialog and closes tray", async ({
    page,
  }) => {
    const items = page.locator(listItemsSelector);
    const firstItem = items.first();
    const toggle = firstItem.locator(".task-item-toggle");
    await toggle.click();

    const moveButton = firstItem
      .locator(".task-item-actions")
      .locator("button", { hasText: "Move" });
    await expect(moveButton).toBeVisible();

    const originalText =
      (await firstItem.locator(".text").textContent())?.trim() ?? "";

    await moveButton.click();

    const moveDialog = page.locator(".move-dialog-content");
    await expect(moveDialog).toBeVisible();
    await expect(toggle).toHaveAttribute("aria-expanded", "false");
    await expect(firstItem.locator(".task-item-actions")).toHaveAttribute(
      "aria-hidden",
      "true"
    );

    const destination = moveDialog
      .locator(".move-dialog-option")
      .filter({ hasText: "Weekend Projects" });
    await destination.click();
    await expect(moveDialog).toBeHidden();

    await page
      .locator(".sidebar-list-button")
      .filter({ hasText: "Weekend Projects" })
      .click();
    await expect(page.locator("[data-role='active-list-title']")).toHaveText(
      "Weekend Projects"
    );

    if (originalText) {
      await expect(
        page
          .locator(listItemsSelector)
          .locator(".text")
          .filter({ hasText: originalText })
          .first()
      ).toBeVisible();
    }
  });

  test.describe("mobile touch", () => {
    test.use({ hasTouch: true });

    test("swipe-left then tap Move opens the move dialog on mobile", async ({
      page,
    }) => {
      await page.setViewportSize({ width: 390, height: 844 });
      const items = page.locator(listItemsSelector);
      const firstItem = items.first();

      // On mobile the options toggle is hidden; the tray opens via a left swipe.
      await expect(firstItem.locator(".task-item-toggle")).toBeHidden();
      await expect(firstItem.locator(".task-move-button")).toBeHidden();
      await expect(firstItem.locator(".task-delete-button")).toBeHidden();
      await swipeLeftToOpenActions(firstItem.locator(".text"));
      const moveButton = firstItem.locator(".task-move-button");
      await expect(moveButton).toBeVisible();

      await moveButton.tap();
      await expect(page.locator(".move-dialog-content")).toBeVisible();
    });

    test("swipe-left moves the task row with the finger on mobile", async ({
      page,
    }) => {
      await page.setViewportSize({ width: 390, height: 844 });
      const firstItem = page.locator(listItemsSelector).first();
      const firstText = firstItem.locator(".text");

      const { move } = await startSwipeLeft(firstText, SWIPE_OPEN_DISTANCE);
      await expect(firstItem).toHaveClass(/task-item-swiping/);

      const translateX = await firstItem.locator(".task-item-body").evaluate(
        (node) => {
          const transform = getComputedStyle(node).transform;
          return transform === "none"
            ? 0
            : new DOMMatrixReadOnly(transform).m41;
        }
      );
      expect(translateX).toBeLessThan(-20);

      await finishTouch(firstText, move);
      await expect(firstItem.locator(".task-move-button")).toBeVisible();
    });

    test("tapping task text starts editing on mobile", async ({ page }) => {
      await page.setViewportSize({ width: 390, height: 844 });
      const firstText = page.locator(listItemsSelector).first().locator(".text");

      await firstText.tap();

      await expect(firstText).toHaveAttribute("contenteditable", "true");
      await expect(firstText).toBeFocused();
    });

    test("touch-scrolling over task text does not start editing", async ({
      page,
      browserName,
    }) => {
      test.skip(
        browserName !== "chromium",
        "Real touch gestures are dispatched through CDP"
      );
      await page.setViewportSize({ width: 390, height: 844 });
      const firstText = page.locator(listItemsSelector).first().locator(".text");
      await firstText.scrollIntoViewIfNeeded();
      const box = await firstText.boundingBox();
      if (!box) {
        throw new Error("Unable to resolve task text bounds");
      }
      const x = box.x + box.width * 0.5;
      const startY = box.y + box.height * 0.5;

      const cdp = await page.context().newCDPSession(page);
      await cdp.send("Input.dispatchTouchEvent", {
        type: "touchStart",
        touchPoints: [{ x, y: startY }],
      });
      for (let step = 1; step <= 10; step += 1) {
        await cdp.send("Input.dispatchTouchEvent", {
          type: "touchMove",
          touchPoints: [{ x, y: startY - step * 15 }],
        });
      }
      await cdp.send("Input.dispatchTouchEvent", {
        type: "touchEnd",
        touchPoints: [],
      });

      await expect(page.locator(".text[contenteditable='true']")).toHaveCount(0);
      await expect(firstText).not.toBeFocused();
    });
  });

  test("task action menu delete prompts confirmation and removes task", async ({
    page,
  }) => {
    const items = page.locator(listItemsSelector);
    const itemCount = await items.count();
    const firstItem = items.first();
    const toggle = firstItem.locator(".task-item-toggle");
    await toggle.click();

    const deleteButton = firstItem
      .locator(".task-item-actions")
      .locator("button", { hasText: "Delete" });
    await expect(deleteButton).toBeVisible();

    const itemText = (await firstItem.locator(".text").textContent())?.trim();

    page.once("dialog", async (dialog) => {
      expect(dialog.message()).toContain(itemText ?? "");
      await dialog.accept();
    });

    await deleteButton.click();

    await expect(firstItem.locator(".task-item-actions")).toHaveAttribute(
      "aria-hidden",
      "true"
    );
    await expect(
      firstItem.locator(".task-item-actions")
    ).not.toHaveClass(/task-item-actions-open/);
    await expect(page.locator(listItemsSelector)).toHaveCount(itemCount - 1);
  });

  test("deleting a task next to a hidden done task keeps that task hidden", async ({
    page,
  }) => {
    const items = page.locator(listItemsSelector);
    const second = items.nth(1);
    const doneText = (await second.locator(".text").textContent())?.trim() ?? "";
    await second.locator("input.done-toggle").check();
    await expect(items.filter({ hasText: doneText })).toHaveCount(0);
    const shownCount = await items.count();

    const first = items.first();
    await first.locator(".task-item-toggle").click();
    page.once("dialog", (dialog) => dialog.accept());
    await first.locator(".task-item-actions button", { hasText: "Delete" }).click();

    await expect(items).toHaveCount(shownCount - 1);
    await expect(items.filter({ hasText: doneText })).toHaveCount(0);
    await expect(page.locator(".text[contenteditable='true']")).not.toHaveText(doneText);
  });

  test("keyboard shortcut moves items while preserving caret position", async ({
    page,
  }) => {
    await addTask(page, "Keyboard Move");
    const items = page.locator(listItemsSelector);
    const activeText = items.first().locator(".text");

    await activeText.click();
    await setCaretPosition(activeText, 3);

    await page.keyboard.press("Control+ArrowDown");

    const movedText = items.nth(1).locator(".text");
    await expect(page.locator(".text[contenteditable='true']")).toContainText(
      "Keyboard Move"
    );
    await expect(movedText).toHaveText("Keyboard Move");
    const offsetAfterDown = await getCaretOffset(movedText);
    expect(offsetAfterDown).toBe(3);

    await page.keyboard.press("Control+ArrowUp");

    const backToTop = items.first().locator(".text");
    await expect(backToTop).toHaveAttribute("contenteditable", "true");
    await expect(backToTop).toHaveText("Keyboard Move");
    const offsetAfterUp = await getCaretOffset(backToTop);
    expect(offsetAfterUp).toBe(3);
  });

  test("keyboard shortcut skips hidden completed items while moving", async ({
    page,
  }) => {
    await gotoWithSnapshot(page, "/?resetStorage=1");
    await setShowDone(page, true);
    await addTask(page, "Visible Bottom");
    await addTask(page, "Hidden Done Two");
    await addTask(page, "Hidden Done One");
    await addTask(page, "Visible Top");

    const items = page.locator(listItemsSelector);
    await items
      .filter({ has: page.locator(".text", { hasText: "Hidden Done One" }) })
      .locator(".done-toggle")
      .check();
    await items
      .filter({ has: page.locator(".text", { hasText: "Hidden Done Two" }) })
      .locator(".done-toggle")
      .check();
    await setShowDone(page, false);

    const visibleTop = items
      .filter({ has: page.locator(".text", { hasText: "Visible Top" }) })
      .locator(".text");
    await expect(visibleTop).toHaveText("Visible Top");
    await visibleTop.click();
    await setCaretPosition(visibleTop, 7);

    await page.keyboard.press("Control+ArrowDown");

    const topIndex = await items
      .filter({ has: page.locator(".text", { hasText: "Visible Top" }) })
      .evaluate((el) =>
        Array.from(el.parentElement?.children ?? [])
          .filter((child) => !child.hasAttribute("hidden"))
          .indexOf(el)
      );
    const bottomIndex = await items
      .filter({ has: page.locator(".text", { hasText: "Visible Bottom" }) })
      .evaluate((el) =>
        Array.from(el.parentElement?.children ?? [])
          .filter((child) => !child.hasAttribute("hidden"))
          .indexOf(el)
      );
    expect(topIndex).toBe(bottomIndex + 1);
    const movedText = items
      .filter({ has: page.locator(".text", { hasText: "Visible Top" }) })
      .locator(".text");
    await expect(movedText).toHaveText("Visible Top");
    await expect(movedText).toHaveAttribute("contenteditable", "true");
    expect(await getCaretOffset(movedText)).toBe(7);
  });

  test("keyboard shortcuts jump to list start and end", async ({ page }) => {
    await gotoWithSnapshot(page, "/?resetStorage=1");
    const items = page.locator(listItemsSelector);
    const thirdText = items.nth(2).locator(".text");
    await thirdText.click();
    await expect(thirdText).toHaveAttribute("contenteditable", "true");

    await page.keyboard.press("Control+End");
    const lastText = items.last().locator(".text");
    await expect(lastText).toHaveAttribute("contenteditable", "true");

    await page.keyboard.press("Control+Home");
    const firstText = items.first().locator(".text");
    await expect(firstText).toHaveAttribute("contenteditable", "true");
  });

  test("jump to end skips hidden completed items", async ({ page }) => {
    await gotoWithSnapshot(page, "/?resetStorage=1");
    await setShowDone(page, false);
    const items = page.locator(listItemsSelector);
    const lastItem = items.last();
    const lastId = await lastItem.getAttribute("data-item-id");
    expect(lastId).not.toBeNull();
    await lastItem.locator("input.done-toggle").check();

    const targetText = items.first().locator(".text");
    await targetText.click();
    await expect(targetText).toHaveAttribute("contenteditable", "true");

    await page.keyboard.press("Control+End");
    const focused = page.locator(".text[contenteditable='true']");
    const focusedId = await focused.evaluate((el) =>
      el.closest("li")?.getAttribute("data-item-id")
    );
    expect(focusedId).not.toBe(lastId);
    await expect(focused.locator("xpath=ancestor::li[1]")).not.toHaveAttribute(
      "data-done",
      "true"
    );
  });

  test("keyboard shortcut toggles completion", async ({ page }) => {
    await gotoWithSnapshot(page, "/?resetStorage=1");
    await setShowDone(page, true);
    const firstItem = page.locator(listItemsSelector).first();
    const checkbox = firstItem.locator("input.done-toggle");
    await expect(checkbox).not.toBeChecked();
    await firstItem.locator(".text").click();
    const itemsBefore = await page.locator(listItemsSelector).count();
    await page.keyboard.press("Control+Enter");
    await expect(checkbox).toBeChecked();
    const itemsAfter = await page.locator(listItemsSelector).count();
    expect(itemsAfter).toBe(itemsBefore);
  });

  test("ctrl+enter hides done item and moves focus when show-done is off", async ({
    page,
  }) => {
    await gotoWithSnapshot(page, "/?resetStorage=1");
    await setShowDone(page, false);
    const items = page.locator(listItemsSelector);
    const firstItem = items.first();
    const firstId = await firstItem.getAttribute("data-item-id");
    expect(firstId).not.toBeNull();
    const firstText = firstItem.locator(".text");
    await firstText.click();
    await expect(firstText).toHaveAttribute("contenteditable", "true");

    await page.keyboard.press("Control+Enter");
    const toggledItem = page.locator(
      `ol.tasklist li[data-item-id="${firstId}"]`
    );
    await expect(toggledItem).toHaveAttribute("data-done", "true");
    await expect(toggledItem).toHaveAttribute("hidden", "");

    const focusedText = items.first().locator(".text");
    await expect(focusedText).toHaveAttribute("contenteditable", "true");
    await expect(focusedText).toBeFocused();
  });

  test("ctrl+enter stays on item when show-done is on", async ({ page }) => {
    await gotoWithSnapshot(page, "/?resetStorage=1");
    await setShowDone(page, true);
    const items = page.locator(listItemsSelector);
    const firstText = items.first().locator(".text");
    await firstText.click();
    await expect(firstText).toHaveAttribute("contenteditable", "true");

    await page.keyboard.press("Control+Enter");
    await expect(items.first()).toHaveAttribute("data-done", "true");
    await expect(items.first()).not.toHaveAttribute("hidden", "");
    await expect(firstText).toHaveAttribute("contenteditable", "true");
  });

  test("dragging reorders tasks within the active list", async ({ page }) => {
    const items = page.locator(listItemsSelector);
    const count = await items.count();
    expect(count).toBeGreaterThan(2);

    const firstText =
      (await items.first().locator(".text").textContent())?.trim() ?? "";
    const secondText =
      (await items.nth(1).locator(".text").textContent())?.trim() ?? "";
    const secondId = await items.nth(1).getAttribute("data-item-id");

    await dragReorderTask(page, items.nth(1), items.nth(4));

    await expect
      .poll(
        async () => {
          const ids =
            (await items.evaluateAll((els) =>
              els.map((el) => el.dataset?.itemId ?? "")
            )) ?? [];
          return ids.indexOf(secondId ?? "");
        },
        { timeout: 5000 }
      )
      .toBeGreaterThan(2);

    const orderedTexts = await page.evaluate(() => {
      const el = document.querySelector("a4-tasklist") as any;
      return el?.state
        ?.items?.map((item: any) => item?.text?.trim?.());
    });
    expect(orderedTexts?.[0]).toBe(firstText);
    expect(orderedTexts).toContain(secondText);
  });

  test("dragging a task up past hidden done tasks drops it where it was dropped", async ({
    page,
  }) => {
    const items = page.locator(listItemsSelector);
    // Done tasks hidden by "Show done" stay in the list, between the others.
    for (const index of [1, 1]) {
      await items.nth(index).locator(".text").click();
      await page.keyboard.press("Control+Enter");
      await page.keyboard.press("Escape");
    }
    await setShowDone(page, false);
    const shownIds = () =>
      items.evaluateAll((els) => els.map((el) => el.dataset?.itemId ?? ""));
    await expect.poll(async () => (await shownIds()).length).toBeGreaterThan(5);
    const initialIds = await shownIds();

    // Onto the top edge of the first task, clear of its middle.
    await dragHandleToTarget(items.nth(3).locator(".handle"), items.nth(0), {
      targetPosition: { x: 8, y: 2 },
    });

    const expectedIds = initialIds.slice();
    const [moved] = expectedIds.splice(3, 1);
    expectedIds.unshift(moved);
    await expect.poll(shownIds, { timeout: 5000 }).toEqual(expectedIds);

    await page.goto("/?sync=0");
    await expect(items.first()).toBeVisible();
    expect(await shownIds()).toEqual(expectedIds);
  });

  test("dragging reorder persists after reload", async ({ page }) => {
    const items = page.locator(listItemsSelector);
    await expect(items.first()).toBeVisible();

    const initialIds = await items.evaluateAll((els) =>
      els.map((el) => el.dataset?.itemId ?? "")
    );
    expect(initialIds.length).toBeGreaterThan(4);

    await dragReorderTask(page, items.nth(1), items.nth(4));

    await expect
      .poll(
        async () =>
          (await items.evaluateAll((els) =>
            els.map((el) => el.dataset?.itemId ?? "")
          )) ?? [],
        { timeout: 5000 }
      )
      .not.toEqual(initialIds);
    const expectedIds =
      (await page.evaluate(() => {
        const el = document.querySelector("a4-tasklist") as any;
        return el?.state?.items?.map((item: any) => item?.id ?? "");
      })) ??
      (await items.evaluateAll((els) =>
        els.map((el) => el.dataset?.itemId ?? "")
      ));

    await page.goto("/?sync=0");
    await expect(page.locator("[data-role='active-list-title']")).toHaveText(
      "Prototype Tasks"
    );
    const idsAfterReload = await page
      .locator(listItemsSelector)
      .evaluateAll((els) => els.map((el) => el.dataset?.itemId ?? ""));
    expect(idsAfterReload).toEqual(expectedIds);
  });

  test("touch dragging reorder persists after reload", async ({ page }) => {
    const items = page.locator(listItemsSelector);
    await expect(items.first()).toBeVisible();

    const initialIds = await items.evaluateAll((els) =>
      els.map((el) => el.dataset?.itemId ?? "")
    );
    expect(initialIds.length).toBeGreaterThan(4);

    await touchDragReorderTask(items.nth(1), items.nth(4));

    await expect
      .poll(
        async () =>
          (await items.evaluateAll((els) =>
            els.map((el) => el.dataset?.itemId ?? "")
          )) ?? [],
        { timeout: 5000 }
      )
      .not.toEqual(initialIds);
    const expectedIds =
      (await page.evaluate(() => {
        const el = document.querySelector("a4-tasklist") as any;
        return el?.state?.items?.map((item: any) => item?.id ?? "");
      })) ??
      (await items.evaluateAll((els) =>
        els.map((el) => el.dataset?.itemId ?? "")
      ));

    await page.goto("/?sync=0");
    await expect(page.locator("[data-role='active-list-title']")).toHaveText(
      "Prototype Tasks"
    );
    const idsAfterReload = await page
      .locator(listItemsSelector)
      .evaluateAll((els) => els.map((el) => el.dataset?.itemId ?? ""));
    expect(idsAfterReload).toEqual(expectedIds);
  });

  test("splitting creates a new item and preserves remainder", async ({
    page,
  }) => {
    const items = page.locator(listItemsSelector);
    const firstTextLocator = items.first().locator(".text");
    const originalFirst = (await firstTextLocator.textContent())?.trim() ?? "";
    const countBefore = await items.count();

    await firstTextLocator.click();
    await firstTextLocator.fill(`Fresh${originalFirst}`);
    await setCaretPosition(firstTextLocator, 5);
    await page.keyboard.press("Enter");
    await expect(items).toHaveCount(countBefore + 1);

    const secondTextLocator = items.nth(1).locator(".text");
    const splitRemainder =
      (await secondTextLocator.textContent())?.trim() ?? "";

    await page.keyboard.press("Escape");
    await expect(secondTextLocator).not.toHaveAttribute(
      "contenteditable",
      "true"
    );

    await expect(items.first().locator(".text")).toHaveText("Fresh");
    const dataBefore = await items
      .first()
      .locator(".text")
      .getAttribute("data-original-text");
    expect(dataBefore).toBe("Fresh");
    const stateAfter = await page.evaluate(() => {
      const el = document.querySelector("a4-tasklist") as any;
      return {
        state: el?.state,
      };
    });
    expect(stateAfter?.state?.items?.[0]?.text).toBe("Fresh");
    const remainderCount =
      stateAfter?.state?.items?.filter(
        (item: any) => item?.text === splitRemainder
      )?.length ?? 0;
    expect(remainderCount).toBe(1);

    await expect(items.first().locator(".text")).toHaveText("Fresh");
    const dataAfter = await items
      .first()
      .locator(".text")
      .getAttribute("data-original-text");
    expect(dataAfter).toBe("Fresh");
  });

  test("dragging task to sidebar leaves no placeholders", async ({ page }) => {
    const destinationButton = page
      .locator(".sidebar-list-button")
      .filter({ hasText: "Weekend Projects" });
    const originalText =
      (
        await page
          .locator(listItemsSelector)
          .first()
          .locator(".text")
          .textContent()
      )?.trim() ?? "";

    await dragTaskToSidebarTarget(
      page,
      page.locator(listItemsSelector).first(),
      destinationButton
    );

    await expect(page.locator("ol.tasklist li.placeholder")).toHaveCount(0);
    await expect(destinationButton).not.toHaveClass(/is-drop-target/);

    await destinationButton.click();
    if (originalText) {
      await expect(
        page
          .locator("ol.tasklist li:not(.placeholder) .text")
          .filter({ hasText: originalText })
      ).toHaveCount(1);
    }
  });

  test("dragging task between lists via sidebar persists across reload", async ({
    page,
  }) => {
    const prototypeButton = page
      .locator(".sidebar-list-button")
      .filter({ hasText: "Prototype Tasks" });
    const weekendButton = page
      .locator(".sidebar-list-button")
      .filter({ hasText: "Weekend Projects" });
    const activeTitle = page.locator("[data-role='active-list-title']");
    const prototypeItems = page
      .locator("a4-tasklist[name='Prototype Tasks']")
      .locator("ol.tasklist li:not(.placeholder)");
    const weekendItems = page
      .locator("a4-tasklist[name='Weekend Projects']")
      .locator("ol.tasklist li:not(.placeholder)");

    const sourceItem = page.locator(listItemsSelector).first();
    const sourceText =
      (await sourceItem.locator(".text").textContent())?.trim() ?? "";
    expect(sourceText.length).toBeGreaterThan(0);

    await dragTaskToSidebarTarget(page, sourceItem, weekendButton);

    await weekendButton.click();
    await expect(activeTitle).toHaveText("Weekend Projects");
    await expect(
      weekendItems.locator(".text").filter({ hasText: sourceText })
    ).toHaveCount(1);

    await prototypeButton.click();
    await expect(activeTitle).toHaveText("Prototype Tasks");
    await expect(
      prototypeItems.locator(".text").filter({ hasText: sourceText })
    ).toHaveCount(0);

    await page.goto("/?sync=0");
    await expect(activeTitle).toHaveText("Prototype Tasks");
    await weekendButton.click();
    await expect(activeTitle).toHaveText("Weekend Projects");
    await expect(
      weekendItems.locator(".text").filter({ hasText: sourceText })
    ).toHaveCount(1);
    await prototypeButton.click();
    await expect(activeTitle).toHaveText("Prototype Tasks");
    await expect(
      prototypeItems.locator(".text").filter({ hasText: sourceText })
    ).toHaveCount(0);
  });

  test("drag-and-drop positions item correctly and persists after reload", async ({
    page,
  }) => {
    await expect(page.locator(listItemsSelector).first()).toBeVisible();
    const items = page.locator(listItemsSelector);

    // Get initial order
    const initialOrder = await items.evaluateAll((elements) =>
      elements.map((el) => ({
        id: el.dataset.itemId,
        text: el.querySelector(".text")!.textContent.trim(),
      }))
    );
    expect(initialOrder.length).toBeGreaterThan(4);
    const initialIds = initialOrder.map((item) => item.id);

    // Select the item to drag - use the second item
    const draggedId = initialOrder[1].id;

    // Drag the item to position 4
    await dragReorderTask(page, items.nth(1), items.nth(4));

    const expectedOrder = await (async () => {
      const deadline = Date.now() + 5000;
      let lastCandidate: string[] | null = null;
      let stableCount = 0;

      while (Date.now() < deadline) {
        const ids =
          (await items.evaluateAll((els) =>
            els.map((el) => el.dataset?.itemId ?? "")
          )) ?? [];
        const draggedIndex = ids.indexOf(draggedId ?? "");
        const isDifferent =
          ids.length === initialIds.length &&
          ids.some((id, idx) => id !== initialIds[idx]);

        if (isDifferent && draggedIndex > 2) {
          const isSameAsLast =
            lastCandidate?.length === ids.length &&
            ids.every((id, idx) => id === lastCandidate?.[idx]);
          if (isSameAsLast) {
            stableCount += 1;
          } else {
            stableCount = 1;
            lastCandidate = ids;
          }

          if (stableCount >= 3) return ids;
        } else {
          stableCount = 0;
          lastCandidate = null;
        }

        await page.waitForTimeout(100);
      }

      throw new Error("Timed out waiting for stable post-drag order");
    })();

    // Reload the page
    await page.goto("/?sync=0");
    await expect(page.locator("[data-role='active-list-title']")).toHaveText(
      "Prototype Tasks"
    );

    // Get the order after reload
    const postReloadItems = page.locator(listItemsSelector);
    const postReloadOrder = await postReloadItems.evaluateAll((elements) =>
      elements.map((el) => el.dataset.itemId)
    );

    expect(postReloadOrder).toEqual(expectedOrder);
  });

  test("deleting a list removes it and selects a fallback list", async ({
    page,
  }) => {
    await page
      .locator(".sidebar-list-button")
      .filter({ hasText: "Weekend Projects" })
      .click();

    page.once("dialog", (dialog) => dialog.accept());
    await openSidebarOptions(page);
    await page.getByRole("button", { name: "Delete list" }).click();

    await expect(
      page
        .locator(".sidebar-list-button")
        .filter({ hasText: "Weekend Projects" })
    ).toHaveCount(0);
    await expect(page.locator("[data-role='active-list-title']")).toHaveText(
      "Work Follow-ups"
    );
    await expect(page.locator(listItemsSelector).first()).toBeVisible();
  });

  test("deleting a newly added list returns to a working list", async ({
    page,
  }) => {
    const listButtons = page.locator(".sidebar-list-button");
    await expect(listButtons).toHaveCount(3);

    page.on("dialog", (dialog) =>
      dialog.type() === "prompt" ? dialog.accept("Short-lived") : dialog.accept()
    );
    await openSidebarOptions(page);
    await page.getByRole("button", { name: "Add list" }).click();
    await page.getByRole("button", { name: "Delete list" }).click();

    await expect(listButtons).toHaveCount(3);
    await expect(listButtons.filter({ hasText: "Short-lived" })).toHaveCount(0);
    await expect(page.locator("[data-role='active-list-title']")).toHaveText(
      "Work Follow-ups"
    );
    await expect(page.locator(listItemsSelector).first()).toBeVisible();
    await expect(
      listButtons.filter({ hasText: "Work Follow-ups" })
    ).toHaveAttribute("aria-current", "true");

    await addTask(page, "Still works");
    await expect(page.locator(listItemsSelector).first()).toContainText(
      "Still works"
    );
  });

  test("multi-list search and move flow", async ({ page }) => {
    const listButtons = page.locator(".sidebar-list-button");
    await expect(listButtons).toHaveCount(3);
    await expect(listButtons.first()).toContainText("Prototype Tasks");
    await expect(listButtons.nth(1)).toContainText("Weekend Projects");

    const searchInput = globalSearchInput(page);
    await searchInput.fill("garage");

    const visibleSections = page.locator(".list-section.is-visible");
    await expect(visibleSections).toHaveCount(3);
    const weekendSection = visibleSections.filter({
      has: page.locator("a4-tasklist[name='Weekend Projects']"),
    });
    const weekendMatches = await weekendSection
      .locator("ol.tasklist li:not(.placeholder):not([hidden])")
      .count();
    expect(weekendMatches).toBeGreaterThan(0);

    await searchInput.fill("");
    await expect(page.locator(".list-section.is-visible")).toHaveCount(1);

    const sourceTextLocator = page
      .locator(listItemsSelector)
      .first()
      .locator(".text");
    const originalText = (await sourceTextLocator.textContent())?.trim() ?? "";
    await sourceTextLocator.focus();
    await page.keyboard.press("Control+Alt+M");

    const targetOption = page
      .locator(".move-dialog-option")
      .filter({ hasText: "Weekend Projects" });
    await expect(targetOption).toBeVisible();
    await targetOption.click();
    await expect(page.locator(".move-dialog-content")).toBeHidden();

    await page
      .locator(".sidebar-list-button")
      .filter({ hasText: "Weekend Projects" })
      .click();

    const movedTop = page.locator(listItemsSelector).first().locator(".text");
    await expect(movedTop).toHaveText(originalText);
  });

  test("alt+? toggles the keyboard shortcuts cheat sheet", async ({ page }) => {
    const dialog = page.locator(".shortcuts-dialog-content");

    // "?" requires Shift on most layouts, so the physical combo is Alt+Shift+/.
    await page.keyboard.press("Alt+Shift+Slash");
    await expect(dialog).toBeVisible();
    await expect(dialog).toContainText("Keyboard shortcuts");
    // The cheat sheet is generated from the shortcut registry, so every
    // shortcut (including the help shortcut itself) is listed with its label.
    await expect(dialog).toContainText("Move the current task to another list");
    await expect(dialog).toContainText("Undo the last action");
    await expect(dialog).toContainText(
      "Show or hide this keyboard shortcuts cheat sheet"
    );
    const keyCount = await dialog.locator("kbd.shortcuts-dialog-key").count();
    expect(keyCount).toBeGreaterThan(12);

    // Escape closes the dialog.
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();

    // Pressing Alt+? again reopens it, and a third press closes it.
    await page.keyboard.press("Alt+Shift+Slash");
    await expect(dialog).toBeVisible();
    await page.keyboard.press("Alt+Shift+Slash");
    await expect(dialog).toBeHidden();
  });

  test("alt+? opens the cheat sheet while editing a task", async ({ page }) => {
    await addTask(page, "Editing target");
    const editor = page.locator(listItemsSelector).first().locator(".text");
    await editor.click();
    await expect(editor).toHaveAttribute("contenteditable", "true");

    const dialog = page.locator(".shortcuts-dialog-content");
    await page.keyboard.press("Alt+Shift+Slash");
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole("button", { name: "Close" })).toBeFocused();
    // The keystroke is intercepted, so "?" is never typed into the task.
    await expect(editor).toHaveText("Editing target");

    // Opening the dialog moves focus to it (committing the in-progress edit);
    // Escape closes it, focus returns to the task, and the text is preserved.
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
    await expect(editor).toHaveText("Editing target");
    await expect(editor).toBeFocused();
  });
});

test("a new list shows its name right away", async ({ page, browserName }) => {
  test.skip(browserName !== "chromium", "CPU throttling uses CDP");
  await gotoWithSnapshot(page, "/?resetStorage=1");
  // On a slow device the sidebar has time to render in between.
  const cdp = await page.context().newCDPSession(page);
  await cdp.send("Emulation.setCPUThrottlingRate", { rate: 6 });
  await page.evaluate(() => {
    const shown: string[] = [];
    (window as unknown as { __listNames: string[] }).__listNames = shown;
    new MutationObserver(() => {
      document
        .querySelectorAll("[data-role='sidebar-list'] .sidebar-list-label")
        .forEach((label) => shown.push(label.textContent ?? ""));
    }).observe(document.body, { subtree: true, childList: true, characterData: true });
  });

  page.once("dialog", (dialog) => dialog.accept("New List"));
  await openSidebarOptions(page);
  await page.locator("[data-role='add-list']").click();
  await expect.poll(() => getSidebarListNames(page)).toContain("New List");

  const shown = await page.evaluate(
    () => (window as unknown as { __listNames: string[] }).__listNames
  );
  expect(shown).not.toContain("Untitled List");
});

test("sidebar count updates after adding a task to a new list", async ({
  page,
}) => {
  await gotoWithSnapshot(page, "/?resetStorage=1");

  page.once("dialog", (dialog) => dialog.accept("New List"));
  await openSidebarOptions(page);
  await page.locator("[data-role='add-list']").click();
  await expect
    .poll(() => getSidebarListNames(page))
    .toHaveLength(4);
  const resolvedNames = await getSidebarListNames(page);
  const newListName = resolvedNames[resolvedNames.length - 1];
  await page
    .locator("[data-role='sidebar-list'] li")
    .filter({ hasText: newListName })
    .locator(".sidebar-list-button")
    .click();
  const before = await getSidebarCountForList(page, newListName);

  await addTask(page, "First task in new list");

  await expect
    .poll(() => getSidebarCountForList(page, newListName))
    .toBe(before + 1);
});

test("sidebar shows item counts on initial load", async ({ page }) => {
  await gotoWithSnapshot(page, "/?resetStorage=1");
  
  // Wait for sidebar to be populated
  await expect
    .poll(() => getSidebarListNames(page))
    .toContain("Prototype Tasks");
  
  // Verify the count is shown and is greater than 0 (not "Empty")
  const count = await getSidebarCountForList(page, "Prototype Tasks");
  expect(count).toBeGreaterThan(0);
});

for (const key of ["Enter", "Escape"] as const) {
  test(`${key} for an input method keeps editing the task`, async ({ page }) => {
    await gotoWithSnapshot(page, "/?sync=0");
    await page.getByRole("button", { name: "Add task" }).click();
    const tasks = page.locator(listItemsSelector);
    const count = await tasks.count();
    const task = tasks.first().locator(".text");
    await expect(task).toBeFocused();

    await pressWhileComposing(page, "日本", key);
    await expect(task).toHaveAttribute("contenteditable", "true");
    await acceptComposition(page, "日本");
    await page.keyboard.type("!");
    await expect(task).toHaveText("日本!");
    await expect(tasks).toHaveCount(count);

    // Enter pressed for the app still splits the task.
    await page.keyboard.press("Enter");
    await expect(tasks).toHaveCount(count + 1);
  });

  test(`${key} for an input method keeps editing the list title`, async ({ page }) => {
    await gotoWithSnapshot(page, "/?sync=0");
    const title = page.locator(".tasklist-title").first();
    await title.click();
    await expect(title).toHaveAttribute("contenteditable", "true");
    await page.keyboard.press("Control+A");

    await pressWhileComposing(page, "日本", key);
    await expect(title).toHaveAttribute("contenteditable", "true");
    await acceptComposition(page, "日本");
    await page.keyboard.type("!");
    await expect(title).toHaveText("日本!");

    // Enter pressed for the app still saves the title.
    await page.keyboard.press("Enter");
    await expect(title).not.toHaveAttribute("contenteditable", "true");
    await expect(title).toHaveText("日本!");
  });
}

test("Escape for an input method keeps a task's note open", async ({ page }) => {
  await gotoWithSnapshot(page, "/?sync=0");
  const item = page.locator(listItemsSelector).first();
  await item.locator(".text").click();
  await item.locator(".task-note-toggle").click();
  const note = item.locator(".task-note-input");
  await expect(note).toBeFocused();
  await pressWhileComposing(page, "日本", "Escape");
  await expect(note).toBeFocused();
});

test("on a phone, Enter and Escape for an input method keep the search open", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await gotoWithSnapshot(page, "/?sync=0");
  await page.locator("[data-role='search-toggle']:visible").click();
  await globalSearchInput(page).click();
  await pressWhileComposing(page, "日本", "Enter");
  await expect(globalSearchInput(page)).toBeFocused();
  await pressWhileComposing(page, "日本", "Escape");
  await expect(globalSearchInput(page)).toBeFocused();
});

test("a new list shows only once it is saved", async ({ page }) => {
  await gotoWithSnapshot(page, "/?sync=0");
  const added = page.locator(".sidebar-list-button", { hasText: "Saved list" });
  await openSidebarOptions(page);
  // A slow device: the store of the lists is busy when the list is added.
  await page.evaluate(async () => {
    const db = await new Promise<IDBDatabase>((resolve, reject) => {
      const request = indexedDB.open("protoLists");
      request.onsuccess = () => resolve(request.result);
      request.onerror = () => reject(request.error);
    });
    const store = db.transaction("registryState", "readwrite").objectStore("registryState");
    const until = performance.now() + 1000;
    const keepBusy = () => {
      if (performance.now() < until) store.count().onsuccess = keepBusy;
    };
    keepBusy();
  });
  page.once("dialog", (dialog) => dialog.accept("Saved list"));
  await page.getByRole("button", { name: "Add list" }).click();
  await expect(added).toBeVisible();

  // Leaving the page right after the list appeared does not lose it.
  await page.goto("/?sync=0");
  await expect(added).toBeVisible();
});
