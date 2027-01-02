// Builds the scripts of the pages, and the stylesheet of the maps, into dist.
import { rm } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { build } from "esbuild";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const outdir = resolve(root, "dist");

await rm(outdir, { recursive: true, force: true });
await build({
  entryPoints: {
    map: resolve(root, "src", "main.ts"),
    "map-base": resolve(root, "src", "map-base.css"),
    "entry-picker": resolve(root, "src", "entry-picker.ts"),
  },
  outdir,
  bundle: true,
  minify: true,
  format: "esm",
  platform: "browser",
  target: "es2022",
});
