import type { Page } from "@playwright/test";
import { pdf, type PdfOptions } from "./pdf";
import { DWELL, expect, test } from "./reader";

async function addPdf(page: Page, pageCount: number, options?: PdfOptions): Promise<string> {
  return add(page, pdf(pageCount, options));
}

async function add(page: Page, file: string): Promise<string> {
  const response = await page.request.post("/test/articles", {
    data: { url: "https://site.example/papers/paper.pdf", title: "A paper", pdf: file },
  });
  expect(response.ok(), await response.text()).toBe(true);
  return `/articles/${await response.text()}`;
}

const progress = (page: Page) => page.locator(".progress");
const pageText = (page: Page, number: number) => page.getByText(`This is page ${number}`, { exact: true });
const backButton = (page: Page) => page.getByRole("button", { name: /Back to page/ });

async function open(page: Page, article: string) {
  await page.goto(article);
  await expect(page.locator(".pdfViewer canvas").first()).toBeVisible();
}

/** Scrolls until the middle of the page is at reading height. */
async function scrollToPage(page: Page, number: number) {
  await page.locator(`.pdfViewer .page[data-page-number="${number}"]`).evaluate((element) => {
    const scroller = element.closest(".pdfscroller")!;
    const { top, height } = element.getBoundingClientRect();
    scroller.scrollBy({
      top: top + height / 2 - scroller.getBoundingClientRect().top - scroller.clientHeight / 4,
      behavior: "instant",
    });
  });
  await expect(progress(page)).toHaveText(new RegExp(`^${number} / `));
}

const savedPosition = async (page: Page, article: string): Promise<number> =>
  (await (await page.request.get(`${article}/position`)).json()).position;

const savedPage = async (page: Page, article: string) => Math.floor((await savedPosition(page, article)) / 1000) + 1;

/** Reads the page and the two before it, so that the place follows. */
async function readUpTo(page: Page, article: string, number: number) {
  for (const next of [number - 2, number - 1, number]) {
    await scrollToPage(page, next);
    await page.waitForTimeout(DWELL);
  }
  await expect.poll(() => savedPage(page, article)).toBe(number);
}

test("a PDF is shown, with its text and images", async ({ page }) => {
  const failed: string[] = [];
  page.on("response", (response) => {
    if (response.status() >= 400) failed.push(response.url());
  });
  await open(page, await addPdf(page, 3, { image: true }));
  await expect(progress(page)).toHaveText("1 / 3");
  await expect(pageText(page, 1)).toBeVisible();
  // The image is decoded with WebAssembly, which the policy has to allow.
  await expect
    .poll(() =>
      page.locator('.page[data-page-number="1"] canvas').first().evaluate((canvas: HTMLCanvasElement) => {
        const x = Math.round((canvas.width * 150) / 595);
        const y = Math.round((canvas.height * (842 - 200)) / 842);
        const [red, green] = canvas.getContext("2d")!.getImageData(x, y, 1, 1).data;
        return red! > 150 && green! < 80;
      }),
    )
    .toBe(true);
  expect(failed).toEqual([]);
});

// Chromium asks for the manifest only to install the page, so it is asked for here.
test("the manifest that a page names needs no sign-in", async ({ page }) => {
  await open(page, await addPdf(page, 1));
  const status = await page.evaluate(async () => {
    const { href } = document.querySelector<HTMLLinkElement>('link[rel="manifest"]')!;
    return (await fetch(href, { credentials: "omit" })).status;
  });
  expect(status).toBe(200);
});

test("the place in a PDF is kept when the reader leaves and comes back", async ({ page }) => {
  const article = await addPdf(page, 30);
  await open(page, article);
  await readUpTo(page, article, 5);
  const saved = await savedPosition(page, article);

  await page.getByRole("link", { name: "Read Later" }).first().click();
  const started = page.getByRole("region", { name: "Continue reading" });
  await expect(started).toContainText("PDF · page 5 of 30");
  await started.getByRole("link", { name: "A paper" }).click();
  await expect(progress(page)).toHaveText("5 / 30");
  await expect(page.locator('.page[data-page-number="5"]')).toBeInViewport();

  // Opening it does not move the place.
  await page.waitForTimeout(DWELL);
  expect(await savedPosition(page, article)).toBe(saved);
});

test("the place in a PDF is the same on a screen of another size", async ({ page }) => {
  const article = await addPdf(page, 30);
  await open(page, article);
  await readUpTo(page, article, 5);
  for (const [width, height] of [[390, 844], [844, 390], [1600, 1000]] as const) {
    await page.setViewportSize({ width, height });
    await expect(progress(page)).toHaveText("5 / 30");
    await page.reload();
    await expect(progress(page)).toHaveText("5 / 30");
    await expect(page.locator('.page[data-page-number="5"]')).toBeInViewport();
  }
});

test("zooming stays at the place", async ({ page }) => {
  const article = await addPdf(page, 30);
  await open(page, article);
  await readUpTo(page, article, 5);
  const fifth = page.locator('.page[data-page-number="5"]');
  const before = (await fifth.boundingBox())!.width;
  await page.getByRole("button", { name: "Zoom in" }).click();
  await page.getByRole("button", { name: "Zoom in" }).click();
  expect((await fifth.boundingBox())!.width).toBeGreaterThan(before * 1.1);
  await expect(progress(page)).toHaveText("5 / 30");
  await expect(fifth).toBeInViewport();
});

test("following a link in a PDF keeps the place, and a button leads back", async ({ page }) => {
  const article = await addPdf(page, 30, { linkTo: 25 });
  await open(page, article);
  await page.locator(".annotationLayer a").click();
  await expect(progress(page)).toHaveText("25 / 30");
  await page.waitForTimeout(DWELL);
  expect(await savedPosition(page, article)).toBe(0);
  await expect(backButton(page)).toHaveText("Back to page 1");
  await backButton(page).click();
  await expect(progress(page)).toHaveText("1 / 30");
  await expect(backButton(page)).toBeHidden();
});

test("the reading list has the page that a PDF was left at", async ({ page }) => {
  const article = await addPdf(page, 30);
  const leave = () => page.getByRole("link", { name: "Read Later" }).first().click();
  const started = page.getByRole("region", { name: "Continue reading" });
  await open(page, article);
  // Without waiting for the place to follow.
  await scrollToPage(page, 3);
  await leave();
  await expect(started).toContainText("page 3 of 30");

  // Far ahead.
  await open(page, article);
  await expect(progress(page)).toHaveText("3 / 30");
  await scrollToPage(page, 20);
  await leave();
  await expect(started).toContainText("page 20 of 30");
});

test("scrolling far ahead in a PDF can be undone", async ({ page }) => {
  const article = await addPdf(page, 30);
  await open(page, article);
  await scrollToPage(page, 20);
  await expect.poll(() => savedPage(page, article)).toBe(20);
  await expect(backButton(page)).toHaveText("Back to page 1");
  await backButton(page).click();
  await expect(progress(page)).toHaveText("1 / 30");
  await expect(backButton(page)).toBeHidden();
  await expect.poll(() => savedPosition(page, article)).toBe(0);
});

test("the end of a PDF can be reached", async ({ page }) => {
  // Slides are less high than the screen.
  const article = await addPdf(page, 12, { size: [800, 450] });
  await page.request.post(`${article}/position`, { form: { position: 10_000 } });
  await open(page, article);
  await expect(progress(page)).toHaveText("11 / 12");
  await page.locator(".pdfscroller").evaluate((scroller) => scroller.scrollTo(0, scroller.scrollHeight));
  await expect(progress(page)).toHaveText("12 / 12");
  await expect.poll(() => savedPosition(page, article)).toBe(12_000);
});

test("a place in a PDF that another device has saved is taken over", async ({ page }) => {
  const article = await addPdf(page, 30);
  await open(page, article);
  await page.request.post(`${article}/position`, { form: { position: 11_500 } });
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  await expect(progress(page)).toHaveText("12 / 30");
});

test("a PDF that cannot be shown can be downloaded", async ({ page }) => {
  const article = await add(page, Buffer.from("%PDF-1.7 and nothing else").toString("base64"));
  await page.goto(article);
  await expect(page.getByRole("alert")).toContainText("cannot be shown");
  const downloading = page.waitForEvent("download");
  await page.getByRole("link", { name: "Download" }).click();
  expect((await downloading).suggestedFilename()).toBe("paper.pdf");
});

test("the bar of a PDF fits a small phone", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 568 });
  const article = await addPdf(page, 30, { linkTo: 25 });
  await open(page, article);
  await page.locator(".annotationLayer a").click();
  await expect(backButton(page)).toBeVisible();
  await page.locator(".savestatus").evaluate((status) => (status.textContent = "Place not saved"));
  for (const part of [page.getByRole("link", { name: "Read Later" }).first(), backButton(page), progress(page)]) {
    const box = (await part.boundingBox())!;
    expect(box.x).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width).toBeLessThanOrEqual(320);
  }
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
});
