import { createHash } from "node:crypto";
import { cp, mkdir, readFile, writeFile } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..", "..");
const distRoot = resolve(root, "dist");

// The page names the script with a hash of its content. After a release the
// browser gets the new page and its headers from the server while the previous
// service worker still answers with the files it cached; an address that worker
// does not know keeps it from running the old script under the new headers.
async function writeIndex() {
  const page = await readFile(resolve(root, "public", "index.html"), "utf8");
  const script = "entrypoints/app.js";
  if (!page.includes(`src="./${script}"`)) throw new Error(`index.html does not load ${script}`);
  let content;
  try {
    content = await readFile(resolve(distRoot, script));
  } catch (err) {
    // The watcher can copy the page before the first script is built.
    if (err.code !== "ENOENT") throw err;
  }
  const version = content ? `?v=${createHash("sha256").update(content).digest("hex").slice(0, 16)}` : "";
  await writeFile(resolve(distRoot, "index.html"), page.replace(`src="./${script}"`, `src="./${script}${version}"`));
}

export async function copyStatic() {
  await mkdir(distRoot, { recursive: true });
  await writeIndex();
  await cp(resolve(root, "public", "manifest.json"), resolve(distRoot, "manifest.json"));
  await cp(resolve(root, "public", "icons"), resolve(distRoot, "icons"), { recursive: true, force: true });
  await writeFile(
    resolve(distRoot, "package.json"),
    JSON.stringify({ type: "module" }, null, 2)
  );
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  await copyStatic();
}
