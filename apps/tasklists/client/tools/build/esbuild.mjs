import { build, context } from "esbuild";
import { resolve, dirname } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..", "..");
const distRoot = resolve(root, "dist");
const entryPoints = {
  "entrypoints/main": resolve(root, "src", "entrypoints", "main.ts"),
  "entrypoints/demo-seeds": resolve(root, "src", "entrypoints", "demo-seeds.ts"),
};

const appVersion = process.env.A4_TASKLISTS_VERSION || "dev";
const options = {
  entryPoints,
  outdir: distRoot,
  bundle: true,
  format: "esm",
  platform: "browser",
  target: "es2020",
  sourcemap: true,
  splitting: true,
  chunkNames: "chunks/[name]-[hash]",
  define: {
    __APP_VERSION__: JSON.stringify(appVersion),
  },
};

const serviceWorkerOptions = {
  entryPoints: {
    sw: resolve(root, "src", "sw", "sw.ts"),
  },
  outdir: distRoot,
  bundle: true,
  format: "iife",
  platform: "browser",
  target: "es2020",
  sourcemap: true,
  define: {
    __APP_VERSION__: JSON.stringify(appVersion),
  },
};

// The stylesheet imports the shared files in web/styles; bundling keeps one
// stylesheet, and the wordmark grain keeps its name.
const styleOptions = {
  entryPoints: {
    styles: resolve(root, "public", "styles.css"),
  },
  outdir: distRoot,
  bundle: true,
  loader: { ".png": "file" },
  assetNames: "[name]",
};

const watch = process.argv.includes("--watch");

if (watch) {
  for (const o of [options, serviceWorkerOptions, styleOptions]) {
    const ctx = await context(o);
    await ctx.watch();
  }
  console.log("esbuild: watching for changes...");
} else {
  await Promise.all([build(options), build(serviceWorkerOptions), build(styleOptions)]);
}
