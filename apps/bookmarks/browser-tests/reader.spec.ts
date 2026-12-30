import { expect, test as base, type Page } from "@playwright/test";

/** Long enough for a paragraph to become the place. */
const DWELL = 2000;

const test = base.extend<{ blocked: string[] }>({
  // Every test has a user of its own, so tests share no data.
  context: async ({ context, baseURL }, use, testInfo) => {
    const user = `${testInfo.testId}-${testInfo.project.name}-${testInfo.repeatEachIndex}-${testInfo.retry}`;
    await context.addCookies([{ name: "a4_dev_user", value: user, url: baseURL }]);
    await use(context);
  },
  // Nothing in these pages may violate their Content-Security-Policy.
  blocked: [
    async ({ page }, use) => {
      const blocked: string[] = [];
      page.on("console", (message) => {
        if (/Content.Security.Policy/i.test(message.text())) blocked.push(message.text());
      });
      await use(blocked);
      expect(blocked).toEqual([]);
    },
    { auto: true },
  ],
});

const sentence = "This sentence is one of many that make the article long enough to scroll through. ";

/** Paragraphs that start with their number. */
const paragraphs = (count: number) =>
  Array.from({ length: count }, (_, i) => `<p>Paragraph ${i + 1}. ${sentence.repeat(4)}</p>`).join("\n");

async function addArticle(page: Page, content = paragraphs(60), title = "A long article"): Promise<string> {
  const response = await page.request.post("/test/articles", {
    data: { url: `https://site.example/${encodeURIComponent(title)}`, title, content },
  });
  expect(response.ok(), await response.text()).toBe(true);
  return `/articles/${await response.text()}`;
}

/** Scrolls until the paragraph is at reading height. */
async function scrollTo(page: Page, paragraph: number) {
  await page.getByText(`Paragraph ${paragraph}.`).evaluate((element) => {
    scrollBy({ top: element.getBoundingClientRect().top - innerHeight / 4 + 10, behavior: "instant" });
  });
  // The page learns of it with the next frame.
  await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))));
}

async function read(page: Page, paragraph: number) {
  await scrollTo(page, paragraph);
  await page.clock.runFor(DWELL);
}

/** Reads the paragraph and the two before it, so that the place follows. */
async function readUpTo(page: Page, paragraph: number) {
  for (const next of [paragraph - 2, paragraph - 1, paragraph]) await read(page, next);
}

/** Expects the marker to be next to the paragraph. */
async function expectPlace(page: Page, paragraph: number) {
  await expect
    .poll(async () => {
      const marker = await page.locator(".place").boundingBox();
      const target = await page.getByText(`Paragraph ${paragraph}.`).boundingBox();
      return marker && target && Math.abs(marker.y - target.y) < 15 && Math.abs(marker.height - target.height) < 30;
    })
    .toBe(true);
}

async function expectAtReadingHeight(page: Page, paragraph: number) {
  await expect
    .poll(() =>
      page
        .getByText(`Paragraph ${paragraph}.`)
        .evaluate((element) => Math.abs(element.getBoundingClientRect().top - innerHeight / 4) < 15),
    )
    .toBe(true);
}

/** Waits until the server has the place that the page shows. */
async function expectSaved(page: Page, article: string, paragraph: number) {
  await page.clock.runFor(500);
  const start = await page.locator(".articletext").evaluate(
    (text, number) => text.textContent!.indexOf(`Paragraph ${number}.`),
    paragraph,
  );
  await expect.poll(async () => (await (await page.request.get(`${article}/position`)).json()).position).toBe(start);
}

test("the place is kept when the reader leaves and comes back", async ({ page }) => {
  await page.clock.install();
  const article = await addArticle(page);
  await page.goto(article);
  await readUpTo(page, 20);
  await expectPlace(page, 20);
  await expectSaved(page, article, 20);

  await page.getByRole("link", { name: "Read Later" }).first().click();
  const started = page.getByRole("region", { name: "Continue reading" });
  await expect(started.getByText(/3\d%, \d+ min left/)).toBeVisible();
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

const positionOf = (page: Page, paragraph: number) =>
  page.locator(".articletext").evaluate((text, number) => text.textContent!.indexOf(`Paragraph ${number}.`), paragraph);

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
  await page.evaluate(() => window.scrollTo({ top: document.documentElement.scrollHeight, behavior: "instant" }));
  await page.waitForTimeout(100);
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
  for (const path of [article, "/readlater", "/bookmarks", "/addbookmark"]) {
    await page.goto(path);
    if (path === "/bookmarks") await page.locator("summary").click();
    for (const width of [320, 360, 375, 390, 430]) {
      await page.setViewportSize({ width, height: 640 });
      expect(await page.evaluate(() => document.documentElement.scrollWidth), `${path} at ${width}`).toBeLessThanOrEqual(width);
    }
  }
});
