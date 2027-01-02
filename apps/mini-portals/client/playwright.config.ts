import type { PlaywrightTestConfig } from "@playwright/test";
import { resolve } from "node:path";

const port = 8092;

const config: PlaywrightTestConfig = {
  testDir: "tests",
  fullyParallel: true,
  use: {
    baseURL: `http://localhost:${port}`,
    actionTimeout: 15_000,
    trace: process.env.CI ? "retain-on-failure" : "off",
  },
  // The portal's server with the client just built, and an empty database in
  // memory. Every test adds the entries it needs.
  webServer: {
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
  },
  projects: [{ name: "chromium", use: { browserName: "chromium" } }],
};

export default config;
