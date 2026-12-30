// Renders the icons for the home screen of phones from icon.svg. Run it after
// changing the SVG and commit the results: node render-icons.mjs
import { chromium } from "@playwright/test";
import { readFile } from "node:fs/promises";
import { resolve } from "node:path";

const images = resolve(import.meta.dirname, "../internal/server/public/images");
const svg = await readFile(resolve(images, "icon.svg"), "utf8");
const sizes = { "icon-192.png": 192, "icon-512.png": 512, "apple-touch-icon.png": 180 };

// Phones cut the icon into a shape of their own. So the yellow of the face fills
// the whole square, and the rest is small enough to stay inside every shape.
const style = `
  body { margin: 0; height: 100vh; display: grid; place-items: center; background: #ffcc33 }
  svg { width: 80%; height: 80% }`;

const browser = await chromium.launch();
try {
  for (const [name, size] of Object.entries(sizes)) {
    const page = await browser.newPage({ viewport: { width: size, height: size } });
    await page.setContent(`<style>${style}</style>${svg}`);
    await page.screenshot({ path: resolve(images, name) });
    await page.close();
  }
} finally {
  await browser.close();
}
