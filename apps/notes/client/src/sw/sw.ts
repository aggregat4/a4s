/// <reference lib="webworker" />

/**
 * Keeps the app shell for offline use (notes-spec §5.6). Notes lives on the
 * device, so the app always opens from the cache, and a new release is
 * fetched in the background and used from the next start.
 */

declare const self: ServiceWorkerGlobalScope;

// A hash of the app's files, injected by tools/build/esbuild.mjs. It changes
// whenever a file changes, so the browser installs this worker again, which
// caches the new files under a new name and drops the old cache.
declare const __BUILD_ID__: string;

const CACHE_NAME = `a4-notes-${__BUILD_ID__}`;
const ASSET_MANIFEST_URL = "./asset-manifest.json";
const SHELL_URL = "./";

async function precache(): Promise<void> {
  const response = await fetch(ASSET_MANIFEST_URL, { cache: "no-store" });
  if (!response.ok) throw new Error(`asset manifest: ${response.status}`);
  const assets = (await response.json()) as string[];
  const cache = await caches.open(CACHE_NAME);
  // cache: "reload" skips the HTTP cache, so this release's files are stored.
  await cache.addAll([SHELL_URL, ...assets].map((url) => new Request(url, { cache: "reload" })));
}

async function dropOldCaches(): Promise<void> {
  for (const name of await caches.keys()) {
    if (name !== CACHE_NAME && name.startsWith("a4-notes-")) await caches.delete(name);
  }
}

async function fromCache(request: Request): Promise<Response> {
  const cache = await caches.open(CACHE_NAME);
  // Every page of the app is the app shell.
  const key = request.mode === "navigate" ? new URL(SHELL_URL, self.location.href).href : request;
  const cached = await cache.match(key);
  return cached ?? fetch(request);
}

self.addEventListener("install", (event) => {
  event.waitUntil(precache().then(() => self.skipWaiting()));
});

self.addEventListener("activate", (event) => {
  event.waitUntil(dropOldCaches().then(() => self.clients.claim()));
});

const SERVER_PATHS = ["/healthz", "/version", "/auth", "/api", "/sync", "/attachments"];

self.addEventListener("fetch", (event) => {
  const { request } = event;
  const url = new URL(request.url);
  if (request.method !== "GET" || url.origin !== self.location.origin) return;
  // The server's own pages and endpoints, signing in among them, always
  // go to the server and are never cached.
  if (SERVER_PATHS.some((p) => url.pathname === p || url.pathname.startsWith(`${p}/`))) return;
  event.respondWith(fromCache(request));
});

// A module, so `self` above is this file's own declaration.
export {};
