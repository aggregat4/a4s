import { build, context } from "esbuild";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..", "..");
// The web app, apart from the compiled tests in dist/src and dist/tests.
export const appRoot = resolve(root, "dist", "app");

const scriptOptions = {
  entryPoints: { main: resolve(root, "src", "entrypoints", "main.ts") },
  outdir: appRoot,
  bundle: true,
  format: "esm",
  platform: "browser",
  target: "es2022",
  sourcemap: true,
};

// The stylesheet imports the shared files in web/styles; bundling keeps one
// stylesheet, and the wordmark grain keeps its name.
const styleOptions = {
  entryPoints: { styles: resolve(root, "public", "styles.css") },
  outdir: appRoot,
  bundle: true,
  loader: { ".png": "file" },
  assetNames: "[name]",
};

if (process.argv.includes("--watch")) {
  for (const o of [scriptOptions, styleOptions]) await (await context(o)).watch();
  console.log("esbuild: watching for changes...");
} else {
  await Promise.all([build(scriptOptions), build(styleOptions)]);
}
