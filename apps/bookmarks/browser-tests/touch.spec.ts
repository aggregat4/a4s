import { expect, test, addArticle, addFailedArticle, expectAtReadingHeight, expectPlace, expectSaved, readUpTo, scrollTo, DWELL } from "./reader";

test.skip(({ hasTouch }) => !hasTouch, "needs a touch screen");

test("the place follows a finger that scrolls", async ({ page, browserName }) => {
  test.skip(browserName !== "chromium", "only Chromium can make the gesture");
  await page.clock.install();
  const article = await addArticle(page);
  await page.goto(article);
  const devtools = await page.context().newCDPSession(page);
  for (let i = 0; i < 2; i++) {
    await devtools.send("Input.synthesizeScrollGesture", { x: 200, y: 600, yDistance: -400, speed: 2000 });
    await page.clock.runFor(DWELL);
  }
  // Where a gesture ends depends on the browser, but the bar is on the screen.
  const position = async () => (await (await page.request.get(`${article}/position`)).json()).position;
  await page.clock.runFor(500);
  await expect.poll(position).toBeGreaterThan(0);
  await expect(page.locator(".place")).toBeInViewport();
});

test("a tap sets the place", async ({ page }) => {
  await page.clock.install();
  const article = await addArticle(page);
  await page.goto(article);
  await page.getByText("Paragraph 2.").tap();
  await expectPlace(page, 2);
  await expectSaved(page, article, 2);
});

test("a tap far away from the place can be undone", async ({ page }) => {
  await page.clock.install();
  const article = await addArticle(page);
  await page.goto(article);
  await readUpTo(page, 10);
  await scrollTo(page, 40);
  await page.getByText("Paragraph 40.").tap();
  await expectPlace(page, 40);
  await page.getByRole("button", { name: "Undo" }).tap();
  await expectPlace(page, 10);
  await expectAtReadingHeight(page, 10);
  await expectSaved(page, article, 10);
  await expect(page.getByRole("button", { name: "Undo" })).toBeHidden();
});

test("the bar fits a small phone with everything in it", async ({ page }) => {
  await page.clock.install();
  await page.setViewportSize({ width: 320, height: 640 });
  await page.goto(await addArticle(page));
  await page.route("**/position", (route) => route.abort());
  await page.getByText("Paragraph 1.").tap();
  await page.clock.runFor(500);
  await expect(page.getByText("Place not saved")).toBeVisible();
  await scrollTo(page, 40);
  await expect(page.getByRole("button", { name: "Back to my place" })).toBeVisible();
  const top = () => page.locator("article").evaluate((element) => element.getBoundingClientRect().top + scrollY);
  const before = await top();
  await page.getByRole("button", { name: "Back to my place" }).tap();
  await expect(page.getByRole("button", { name: "Back to my place" })).toBeHidden();
  expect(await top(), "the bar does not move the text").toBe(before);
  await scrollTo(page, 40);
  const parts = page.locator(".readerbar > :visible");
  for (const part of await parts.all()) {
    const { x, width } = (await part.boundingBox())!;
    expect(x, await part.innerText()).toBeGreaterThanOrEqual(0);
    expect(x + width, await part.innerText()).toBeLessThanOrEqual(320);
  }
});

test("everything is large enough for a finger", async ({ page }) => {
  const article = await addArticle(page);
  for (const title of ["One", "Two"]) await addArticle(page, "<p>Text</p>", title);
  for (const title of ["Three", "Four"]) await addFailedArticle(page, title);
  for (const path of [article, "/readlater", "/readlater/downloads", "/bookmarks", "/addbookmark"]) {
    await page.goto(path);
    const small = await page.evaluate(() =>
      [...document.querySelectorAll<HTMLElement>("button, summary, nav a, li a, footer a, .actions a, .bmactionbar a, input:not([type=checkbox], [type=hidden]), label:has([type=checkbox])")]
        .filter((element) => element.checkVisibility())
        // Something may extend what can be tapped beyond the element.
        .filter((element) => Math.max(element.offsetHeight, parseFloat(getComputedStyle(element, "::after").height) || 0) < 43.5)
        .map((element) => `${element.localName} ${element.innerText.trim()} ${element.offsetHeight} ${getComputedStyle(element, "::after").height}`),
    );
    expect(small, path).toEqual([]);
  }
});
