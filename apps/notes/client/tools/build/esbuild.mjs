// Builds the web app into dist/app: the script, the stylesheet, the static
// files, the list of files the service worker caches, and the service worker.
import { createHash } from "node:crypto";
import { cp, mkdir, readFile, readdir, writeFile } from "node:fs/promises";
import { dirname, relative, resolve, sep } from "node:path";
import { fileURLToPath } from "node:url";
import { build } from "esbuild";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..", "..");
// The web app, apart from the compiled tests in dist/src and dist/tests.
const appRoot = resolve(root, "dist", "app");

await mkdir(appRoot, { recursive: true });
await Promise.all([
  build({
    entryPoints: { main: resolve(root, "src", "entrypoints", "main.ts") },
    outdir: appRoot,
    bundle: true,
    minify: true,
    format: "esm",
    platform: "browser",
    target: "es2022",
    sourcemap: true,
    // The release build names the version it builds; any other build is "dev".
    define: { __APP_VERSION__: JSON.stringify(process.env.A4_APP_VERSION || "dev") },
  }),
  // The stylesheet imports the shared files in web/styles; bundling keeps
  // one stylesheet, and the wordmark grain keeps its name.
  build({
    entryPoints: { styles: resolve(root, "public", "styles.css") },
    outdir: appRoot,
    bundle: true,
    minify: true,
    loader: { ".png": "file" },
    assetNames: "[name]",
  }),
  cp(resolve(root, "public", "index.html"), resolve(appRoot, "index.html")),
  cp(resolve(root, "public", "manifest.json"), resolve(appRoot, "manifest.json")),
  cp(resolve(root, "public", "icons"), resolve(appRoot, "icons"), { recursive: true }),
]);

// Every file the app needs offline, and a hash of them all.
const assets = [];
const hash = createHash("sha256");
for (const file of (await readdir(appRoot, { recursive: true, withFileTypes: true }))
  .filter((e) => e.isFile())
  .map((e) => resolve(e.parentPath, e.name))
  .sort()) {
  const path = relative(appRoot, file).split(sep).join("/");
  if (path.endsWith(".map") || path === "sw.js" || path === "asset-manifest.json") continue;
  assets.push(`./${path}`);
  hash.update(path).update("\0").update(await readFile(file)).update("\0");
}
await writeFile(resolve(appRoot, "asset-manifest.json"), JSON.stringify(assets, null, 2) + "\n");

await build({
  entryPoints: { sw: resolve(root, "src", "sw", "sw.ts") },
  outdir: appRoot,
  bundle: true,
  minify: true,
  format: "iife",
  platform: "browser",
  target: "es2022",
  define: { __BUILD_ID__: JSON.stringify(hash.digest("hex").slice(0, 16)) },
});
