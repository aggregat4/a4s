import type { PlaywrightTestConfig } from "@playwright/test";
import { resolve } from "node:path";

// The portal's server with the client just built, and an empty database in
// memory. Tests add the entries they need.
const portal = (port: number, settings = "portal.json") => ({
  command: "go run ./apps/mini-portals/cmd/server",
  cwd: resolve(__dirname, "..", "..", ".."),
  env: {
    PORT: String(port),
    MINIPORTALS_AUTH_MODE: "dev",
    MINIPORTALS_DB_PATH: ":memory:",
    MINIPORTALS_CONFIG: resolve(__dirname, "tests", settings),
    MINIPORTALS_CLIENT_DIR: resolve(__dirname, "dist"),
  },
  url: `http://localhost:${port}/healthz`,
  timeout: 120_000,
  reuseExistingServer: false,
});
const project = (name: string, port: number) => ({
  name,
  testMatch: `${name}.spec.ts`,
  use: { browserName: "chromium" as const, baseURL: `http://localhost:${port}` },
});

const config: PlaywrightTestConfig = {
  testDir: "tests",
  fullyParallel: true,
  use: {
    actionTimeout: 5_000,
    trace: process.env.CI ? "retain-on-failure" : "off",
  },
  // The overview map shows every entry, and the review every suggestion, so
  // their tests have portals of their own.
  webServer: [
    portal(8092),
    portal(8093),
    portal(8094, "portal-review.json"),
    { command: "node tests/wikidata.mjs", url: "http://localhost:8095/", reuseExistingServer: false },
  ],
  projects: [project("entry-map", 8092), project("entry-edit", 8092), project("entry-picker", 8092), project("overview-map", 8093), project("location-review", 8094)],
};

export default config;
