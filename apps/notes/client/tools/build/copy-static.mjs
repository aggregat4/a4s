import { mkdir, writeFile } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..", "..");
const distRoot = resolve(root, "dist");

// The compiled sources and tests are ES modules. The web app in dist/app is
// built by esbuild.mjs.
await mkdir(distRoot, { recursive: true });
await writeFile(resolve(distRoot, "package.json"), JSON.stringify({ type: "module" }, null, 2));
