import { cp, mkdir, writeFile } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..", "..");
const distRoot = resolve(root, "dist");

export async function copyStatic() {
  await mkdir(resolve(distRoot, "app"), { recursive: true });
  // The compiled sources and tests are ES modules.
  await writeFile(resolve(distRoot, "package.json"), JSON.stringify({ type: "module" }, null, 2));
  await cp(resolve(root, "public", "index.html"), resolve(distRoot, "app", "index.html"));
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  await copyStatic();
}
