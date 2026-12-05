// Renders the PNG icons from public/icons/icon.svg. Run it after changing
// the SVG and commit the results: node tools/icons/render-icons.mjs
import { chromium } from "@playwright/test";
import { readFile } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const icons = resolve(dirname(fileURLToPath(import.meta.url)), "..", "..", "public", "icons");
const svg = await readFile(resolve(icons, "icon.svg"), "utf8");
const sizes = { "icon-192.png": 192, "icon-512.png": 512, "apple-touch-icon.png": 180 };

const browser = await chromium.launch();
try {
  for (const [name, size] of Object.entries(sizes)) {
    const page = await browser.newPage({ viewport: { width: size, height: size } });
    await page.setContent(`<style>body{margin:0}svg{display:block;width:${size}px;height:${size}px}</style>${svg}`);
    await page.screenshot({ path: resolve(icons, name), omitBackground: false });
    await page.close();
  }
} finally {
  await browser.close();
}
