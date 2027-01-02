import { test as base, expect, type Page } from "@playwright/test";
import { tile } from "./tile";

export interface TileServer {
  /** The Referer header of each tile asked for. */
  referrers: (string | undefined)[];
}

export const test = base.extend<{ tiles: TileServer; errors: string[] }>({
  // The tile server the test portal names.
  tiles: [
    async ({ page }, use) => {
      const tiles: TileServer = { referrers: [] };
      await page.route("https://tiles.example/**", async (route) => {
        tiles.referrers.push(await route.request().headerValue("referer") ?? undefined);
        await route.fulfill({
          body: tile,
          contentType: "application/vnd.mapbox-vector-tile",
          headers: { "Access-Control-Allow-Origin": "*" },
        });
      });
      await use(tiles);
    },
    { auto: true },
  ],
  // Every test fails on an error in the page, such as something its
  // security policy blocks.
  errors: [
    async ({ page }, use) => {
      const errors: string[] = [];
      page.on("pageerror", (error) => errors.push(error.message));
      page.on("console", (message) => {
        if (message.type() === "error") errors.push(message.text());
      });
      await use(errors);
      expect(errors).toEqual([]);
    },
    { auto: true },
  ],
});
export { expect };

/** addEntry adds an entry as a curator does, and returns its public path. */
export async function addEntry(page: Page, title: string, locations: string, post = ""): Promise<string> {
  const response = await page.request.post("/curate/entries", { form: { title, locations, post } });
  expect(response.ok()).toBe(true);
  return new URL(response.url()).pathname.replace("/curate/entries/", "/works/");
}

/** colorAt reads the colour the map shows at a point, as [r, g, b]. */
export function colorAt(page: Page, x: number, y: number): Promise<number[] | undefined> {
  return page.locator(".map canvas").first().evaluate((element, [x, y]) => {
    const canvas = element as HTMLCanvasElement;
    const scale = canvas.width / canvas.getBoundingClientRect().width;
    return [...canvas.getContext("2d")!.getImageData(x * scale, y * scale, 1, 1).data.slice(0, 3)];
  }, [x, y]);
}

// The base stylesheet's --portal-map-marker.
export const markerColor = [0x1d, 0x4f, 0x91];
