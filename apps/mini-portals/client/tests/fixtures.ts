import { test as base, expect, type Page } from "@playwright/test";
import { imageTile, tile } from "./tile";

export interface TileServer {
  /** The Referer header of each tile asked for. */
  referrers: (string | undefined)[];
  urls: string[];
}

export const test = base.extend<{ tiles: TileServer; errors: string[] }>({
  // The tile servers the test portals name.
  tiles: [
    async ({ page }, use) => {
      const tiles: TileServer = { referrers: [], urls: [] };
      await page.route("https://tiles.example/**", async (route) => {
        tiles.referrers.push(await route.request().headerValue("referer") ?? undefined);
        tiles.urls.push(route.request().url());
        await route.fulfill({
          body: tile,
          contentType: "application/vnd.mapbox-vector-tile",
          headers: { "Access-Control-Allow-Origin": "*" },
        });
      });
      await page.route("https://images.example/**", async (route) => {
        tiles.referrers.push(await route.request().headerValue("referer") ?? undefined);
        tiles.urls.push(route.request().url());
        await route.fulfill({
          body: imageTile(imageColor),
          contentType: "image/png",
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

/** countColor counts the map's pixels of a colour. */
export function countColor(page: Page, color: number[]): Promise<number> {
  return page.locator(".map canvas").first().evaluate((element, [red, green, blue]) => {
    const canvas = element as HTMLCanvasElement;
    const { data } = canvas.getContext("2d")!.getImageData(0, 0, canvas.width, canvas.height);
    let count = 0;
    for (let i = 0; i < data.length; i += 4) {
      if (data[i] === red && data[i + 1] === green && data[i + 2] === blue) count++;
    }
    return count;
  }, color);
}

// The base stylesheet's --portal-map-marker, -water and -label.
export const markerColor = [0x1d, 0x4f, 0x91];
export const waterColor = [0xcf, 0xdd, 0xe6];
export const labelColor = [0x55, 0x52, 0x4c];
// The colour of the tiles that are images.
export const imageColor = [0xaa, 0xd3, 0xdf];

/** markers finds the markers on the map, left to right, by the middle of
 *  their pixels in the marker colour. They must not overlap sideways. */
export function markers(page: Page): Promise<{ x: number; y: number }[]> {
  return page.locator(".map canvas").first().evaluate((element, [red, green, blue]) => {
    const canvas = element as HTMLCanvasElement;
    const scale = canvas.width / canvas.getBoundingClientRect().width;
    const { data, width, height } = canvas.getContext("2d")!.getImageData(0, 0, canvas.width, canvas.height);
    const found: { from: number; to: number; top: number; bottom: number }[] = [];
    for (let x = 0; x < width; x++) {
      for (let y = 0; y < height; y++) {
        const i = (y * width + x) * 4;
        if (data[i] !== red || data[i + 1] !== green || data[i + 2] !== blue) continue;
        let marker = found.at(-1);
        if (!marker || x > marker.to + 3) found.push(marker = { from: x, to: x, top: y, bottom: y });
        marker.to = x;
        marker.top = Math.min(marker.top, y);
        marker.bottom = Math.max(marker.bottom, y);
      }
    }
    return found.map((m) => ({ x: (m.from + m.to) / 2 / scale, y: (m.top + m.bottom) / 2 / scale }));
  }, markerColor);
}
