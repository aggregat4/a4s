import {
  addArticle,
  addFailedArticle,
  DWELL,
  expect,
  expectAtReadingHeight,
  expectPlace,
  expectSaved,
  paragraphs,
  positionOf,
  read,
  readUpTo,
  scrollTo,
  sentence,
  test,
} from "./reader";

test("the place is kept when the reader leaves and comes back", async ({ page }) => {
  await page.clock.install();
  const article = await addArticle(page);
  await page.goto(article);
  await readUpTo(page, 20);
  await expectPlace(page, 20);
  await expectSaved(page, article, 20);
  const progress = await page.locator(".progress").innerText();

  await page.getByRole("link", { name: "Read Later" }).first().click();
  const started = page.getByRole("region", { name: "Continue reading" });
  await expect(started.getByText(/3\d% · [\d,]+ words left/)).toBeVisible();
  await expect(started, "the list says the same as the article").toContainText(progress);
  await started.getByRole("link", { name: "A long article" }).click();
  await expectPlace(page, 20);
  await expectAtReadingHeight(page, 20);

  // Opening the article does not move the place.
  await page.clock.runFor(DWELL);
  await expectSaved(page, article, 20);
});

test("the place is the same on a screen of another size", async ({ page, browser, context }) => {
  await page.clock.install();
  const article = await addArticle(page);
  await page.goto(article);
  await readUpTo(page, 30);
  await expectSaved(page, article, 30);

  const other = await browser.newContext({ viewport: { width: 820, height: 1180 }, storageState: await context.storageState() });
  const tablet = await other.newPage();
  await tablet.goto(new URL(article, page.url()).href);
  await expectPlace(tablet, 30);
  await expectAtReadingHeight(tablet, 30);

  // Turning the tablet keeps the place where it is.
  await tablet.setViewportSize({ width: 1180, height: 820 });
  await expectPlace(tablet, 30);
  await expectAtReadingHeight(tablet, 30);
  await other.close();
});

test("a page that comes back to the front goes to the place of another device", async ({ page }) => {
  await page.clock.install();
  const article = await addArticle(page);
  await page.goto(article);
  await page.request.post(`${article}/position`, { form: { position: await positionOf(page, 40) } });
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  await expectPlace(page, 40);
  await expectAtReadingHeight(page, 40);
});

test("scrolling past, looking back and jumping ahead do not move the place", async ({ page }) => {
  await page.clock.install();
  const article = await addArticle(page);
  await page.goto(article);
  await readUpTo(page, 10);
  await expectPlace(page, 10);

  // Past
  for (const paragraph of [11, 12, 13]) {
    await scrollTo(page, paragraph);
    await page.clock.runFor(DWELL / 4);
  }
  await expectPlace(page, 10);
  // Back, with the place still on the screen
  await read(page, 9);
  await expectPlace(page, 10);
  // Ahead
  await read(page, 50);
  await expectPlace(page, 10);
  const back = page.getByRole("button", { name: "Back to my place" });
  await expect(back).toBeVisible();
  await back.click();
  await expectAtReadingHeight(page, 10);
  await expect(back).toBeHidden();
  await expectSaved(page, article, 10);
});

test("reading on far away moves the place", async ({ page }) => {
  await page.clock.install();
  const article = await addArticle(page);
  await page.goto(article);
  await readUpTo(page, 42);
  await expectPlace(page, 42);
  await expect(page.getByRole("button", { name: "Back to my place" })).toBeHidden();
  await expectSaved(page, article, 42);
});

test("the end of an article can be reached", async ({ page }) => {
  await page.clock.install();
  const article = await addArticle(page, paragraphs(12));
  await page.goto(article);
  for (let paragraph = 1; paragraph <= 12; paragraph++) await read(page, paragraph);
  await page.evaluate(
    () =>
      new Promise<void>((resolve) => {
        const before = window.scrollY;
        addEventListener("scroll", () => resolve(), { once: true });
        window.scrollTo({ top: document.documentElement.scrollHeight, behavior: "instant" });
        if (window.scrollY === before) resolve();
      }),
  );
  await page.clock.runFor(DWELL);
  await expectSaved(page, article, 12);
  await page.reload();
  await expectPlace(page, 12);
});

test("clicking a paragraph and pressing keys set the place", async ({ page }) => {
  const article = await addArticle(page);
  await page.goto(article);
  await page.getByText("Paragraph 2.").click();
  await expectPlace(page, 2);
  await page.keyboard.press("j");
  await expectPlace(page, 3);
  await expectAtReadingHeight(page, 3);
  await page.keyboard.press("k");
  await expectPlace(page, 2);
  await expect
    .poll(async () => (await (await page.request.get(`${article}/position`)).json()).position)
    .toBe(await positionOf(page, 2));
});

test("a click that ends a selection does not move the place", async ({ page }) => {
  await page.goto(await addArticle(page));
  await page.getByText("Paragraph 1.").evaluate((element) => getSelection()!.selectAllChildren(element));
  await page.getByText("Paragraph 2.").click();
  await expect.poll(() => page.evaluate(() => getSelection()!.isCollapsed)).toBe(true);
  await expectPlace(page, 1);
  await page.getByText("Paragraph 2.").click();
  await expectPlace(page, 2);
});

test("text without paragraphs is divided at its empty lines", async ({ page }) => {
  const lines = Array.from({ length: 30 }, (_, i) => `Paragraph ${i + 1}. ${sentence.repeat(3)}`).join("<br><br>");
  const article = await addArticle(page, `<table><tbody><tr><td>${lines}</td></tr></tbody></table>`);
  await page.goto(article);
  for (let i = 0; i < 4; i++) await page.keyboard.press("j");
  await expect
    .poll(async () => (await (await page.request.get(`${article}/position`)).json()).position)
    .toBe(await positionOf(page, 5));
});

test("a place that cannot be saved is reported, and saved later", async ({ page }) => {
  const article = await addArticle(page);
  await page.goto(article);
  await page.route("**/position", (route) => route.abort());
  await page.keyboard.press("j");
  await expect(page.getByText("Place not saved")).toBeVisible();
  await page.unroute("**/position");
  await page.evaluate(() => dispatchEvent(new Event("online")));
  await expect(page.getByText("Place not saved")).toBeHidden();
  expect((await (await page.request.get(`${article}/position`)).json()).position).toBe(await positionOf(page, 2));
});

test("a slow request does not replace a newer place", async ({ page }) => {
  const article = await addArticle(page);
  await page.goto(article);
  let sent = 0;
  let finished = 0;
  await page.route("**/position", async (route) => {
    if (route.request().method() === "POST" && ++sent === 1) await new Promise((resolve) => setTimeout(resolve, 1000));
    await route.continue();
  });
  page.on("requestfinished", (request) => {
    if (request.method() === "POST") finished++;
  });
  await page.getByText("Paragraph 2.").click();
  await expect.poll(() => sent).toBe(1);
  await page.keyboard.press("j");
  await expect.poll(() => finished).toBe(2);
  await page.reload();
  await expectPlace(page, 3);
});

test("articles are marked as read and unread", async ({ page }) => {
  const article = await addArticle(page);
  await page.goto(article);
  await page.getByRole("button", { name: "Mark as read" }).click();
  await expect(page).toHaveURL("/readlater");
  await expect(page.getByText("Nothing here.")).toBeVisible();
  await page.getByText("Read", { exact: true }).click();
  await page.getByRole("button", { name: "Mark as unread" }).click();
  await expect(page.getByRole("region", { name: "Unread" }).getByRole("link", { name: "A long article" })).toBeVisible();

  await page.goto("/bookmarks");
  await page.getByRole("link", { name: "Read", exact: true }).click();
  await expect(page).toHaveURL(article);
});

test("the order of the unread articles can be changed and is remembered", async ({ page }) => {
  for (const title of ["First", "Second", "Third"]) await addArticle(page, "<p>Text</p>", title);
  const titles = page.getByRole("region", { name: "Unread" }).getByRole("listitem").getByRole("link");
  await page.goto("/readlater");
  await expect(titles).toHaveText(["Third", "Second", "First"]);
  await page.getByRole("link", { name: "Oldest first" }).click();
  await expect(titles).toHaveText(["First", "Second", "Third"]);
  await expect(page.getByRole("link", { name: "Oldest first" })).toHaveAttribute("aria-current", "true");

  await titles.first().click();
  await page.getByRole("link", { name: "Read Later" }).first().click();
  await expect(titles).toHaveText(["First", "Second", "Third"]);
  await page.getByRole("link", { name: "Newest first" }).click();
  await expect(titles).toHaveText(["Third", "Second", "First"]);
});

test("failed downloads are listed and can be tried again", async ({ page }) => {
  await addArticle(page, "<p>Text</p>", "Stored");
  await page.goto("/readlater");
  await expect(page.getByRole("link", { name: "Downloads" })).toBeHidden();

  for (const title of ["First", "Second", "Third"]) await addFailedArticle(page, title);
  await page.reload();
  await expect(page.getByText("Downloads: 1 downloaded · 3 failed")).toBeVisible();
  await page.getByRole("link", { name: "Downloads" }).click();
  const failed = page.getByRole("region", { name: "Failed" }).getByRole("listitem");
  const waiting = page.getByRole("region", { name: "Waiting" }).getByRole("listitem");
  await expect(failed.getByRole("link")).toHaveText(["Third", "Second", "First"]);
  await expect(waiting).toHaveCount(0);

  await page.getByRole("button", { name: "Try again: Second" }).click();
  await expect(failed.getByRole("link")).toHaveText(["Third", "First"]);
  await expect(waiting.getByRole("link")).toHaveText(["Second"]);
  await page.getByRole("button", { name: "Try all again" }).click();
  await expect(waiting).toHaveCount(3);
  await expect(failed).toHaveCount(0);

  await page.getByRole("link", { name: "Read Later" }).click();
  await expect(page.getByText("Downloads: 1 downloaded · 3 waiting")).toBeVisible();
});

test("images are shown from Bookmarks and keep their space", async ({ page }) => {
  const elsewhere: string[] = [];
  page.on("request", (request) => {
    if (!request.url().startsWith("http://localhost:")) elsewhere.push(request.url());
  });
  const article = await addArticle(
    page,
    `<p>Before</p><p><img src="https://img.example/stored.png" alt="A chart"></p><p><img src="https://img.example/gone.png" alt="A cat"></p>`,
  );
  await page.goto(article);
  const chart = page.getByRole("img", { name: "A chart" });
  await expect.poll(() => chart.evaluate((image: HTMLImageElement) => image.naturalWidth)).toBe(1200);
  const { width, height } = (await chart.boundingBox())!;
  expect(width / height).toBeCloseTo(1.5, 1);
  await expect(page.getByRole("img", { name: "Image not available: A cat" })).toBeVisible();
  expect(elsewhere).toEqual([]);
});

test("no page is wider than the screen of a phone", async ({ page }) => {
  const long = "averylongwordwithoutanyspaces".repeat(8);
  const article = await addArticle(
    page,
    `<p>${long}</p><p><a href="https://a.example/${long}">https://a.example/${long}</a></p><pre>${long}</pre>` +
      `<table><tbody><tr>${"<td>A table cell with text</td>".repeat(12)}</tr></tbody></table><p><img src="https://img.example/stored.png"></p>`,
    `A title with ${long}`,
  );
  await addFailedArticle(page, `A failed download of ${long}`);
  for (const path of [article, "/readlater", "/readlater/downloads", "/bookmarks", "/addbookmark"]) {
    await page.goto(path);
    if (path === "/bookmarks") await page.locator("summary").first().click();
    for (const width of [320, 360, 375, 390, 430]) {
      await page.setViewportSize({ width, height: 640 });
      expect(await page.evaluate(() => document.documentElement.scrollWidth), `${path} at ${width}`).toBeLessThanOrEqual(width);
    }
  }
});
