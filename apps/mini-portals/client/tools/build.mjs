// Builds the script and the stylesheet of the pages with a map into dist.
import { rm } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { build } from "esbuild";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const outdir = resolve(root, "dist");

await rm(outdir, { recursive: true, force: true });
await build({
  entryPoints: { map: resolve(root, "src", "main.ts"), "map-base": resolve(root, "src", "map-base.css") },
  outdir,
  bundle: true,
  minify: true,
  format: "esm",
  platform: "browser",
  target: "es2022",
});
