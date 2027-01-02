import type { PlaywrightTestConfig } from "@playwright/test";
import { resolve } from "node:path";

// The portal's server with the client just built, and an empty database in
// memory. Tests add the entries they need.
const portal = (port: number) => ({
  command: "go run ./apps/mini-portals/cmd/server",
  cwd: resolve(__dirname, "..", "..", ".."),
  env: {
    PORT: String(port),
    MINIPORTALS_AUTH_MODE: "dev",
    MINIPORTALS_DB_PATH: ":memory:",
    MINIPORTALS_CONFIG: resolve(__dirname, "tests", "portal.json"),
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
  // The overview map shows every entry, so its test has a portal of its own.
  webServer: [portal(8092), portal(8093)],
  projects: [project("entry-map", 8092), project("overview-map", 8093)],
};

export default config;
