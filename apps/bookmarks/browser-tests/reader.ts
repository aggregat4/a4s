// What the tests of the article page share.
import { expect, test as base, type Page } from "@playwright/test";

/** Long enough for a paragraph to become the place. */
export const DWELL = 2000;

export const test = base.extend<{ blocked: string[] }>({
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

export const sentence = "This sentence is one of many that make the article long enough to scroll through. ";

/** Paragraphs that start with their number. */
export const paragraphs = (count: number) =>
  Array.from({ length: count }, (_, i) => `<p>Paragraph ${i + 1}. ${sentence.repeat(4)}</p>`).join("\n");

export async function addArticle(page: Page, content = paragraphs(60), title = "A long article"): Promise<string> {
  const response = await page.request.post("/test/articles", {
    data: { url: `https://site.example/${encodeURIComponent(title)}`, title, content },
  });
  expect(response.ok(), await response.text()).toBe(true);
  return `/articles/${await response.text()}`;
}

/** Adds an article whose download has failed for good. */
export async function addFailedArticle(page: Page, title: string) {
  const response = await page.request.post("/test/articles", {
    data: { url: `https://site.example/${encodeURIComponent(title)}`, title, failed: true },
  });
  expect(response.ok(), await response.text()).toBe(true);
}

/** Scrolls until the paragraph is at reading height. */
export async function scrollTo(page: Page, paragraph: number) {
  await page.getByText(`Paragraph ${paragraph}.`).evaluate(
    (element) =>
      new Promise<void>((resolve) => {
        const before = window.scrollY;
        // The page listens too, and was first. Animation frames do not tell,
        // because the tests control the clock.
        addEventListener("scroll", () => resolve(), { once: true });
        window.scrollBy({ top: element.getBoundingClientRect().top - innerHeight / 4 + 10, behavior: "instant" });
        if (window.scrollY === before) resolve();
      }),
  );
}

export async function read(page: Page, paragraph: number) {
  await scrollTo(page, paragraph);
  await page.clock.runFor(DWELL);
}

/** Reads the paragraph and the two before it, so that the place follows. */
export async function readUpTo(page: Page, paragraph: number) {
  for (const next of [paragraph - 2, paragraph - 1, paragraph]) await read(page, next);
}

/** Expects the marker to be next to the paragraph. */
export async function expectPlace(page: Page, paragraph: number) {
  await expect
    .poll(async () => {
      const marker = await page.locator(".place").boundingBox();
      const target = await page.getByText(`Paragraph ${paragraph}.`).boundingBox();
      return marker && target && Math.abs(marker.y - target.y) < 15 && Math.abs(marker.height - target.height) < 30;
    })
    .toBe(true);
}

export async function expectAtReadingHeight(page: Page, paragraph: number) {
  await expect
    .poll(() =>
      page
        .getByText(`Paragraph ${paragraph}.`)
        .evaluate((element) => Math.abs(element.getBoundingClientRect().top - innerHeight / 4) < 15),
    )
    .toBe(true);
}

/** Waits until the server has the place that the page shows. */
export async function expectSaved(page: Page, article: string, paragraph: number) {
  await page.clock.runFor(500);
  const start = await page.locator(".articletext").evaluate(
    (text, number) => text.textContent!.indexOf(`Paragraph ${number}.`),
    paragraph,
  );
  await expect.poll(async () => (await (await page.request.get(`${article}/position`)).json()).position).toBe(start);
}

export const positionOf = (page: Page, paragraph: number) =>
  page.locator(".articletext").evaluate((text, number) => text.textContent!.indexOf(`Paragraph ${number}.`), paragraph);

export { expect };
