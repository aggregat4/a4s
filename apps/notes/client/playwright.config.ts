import type { PlaywrightTestConfig } from "@playwright/test";
import { resolve } from "node:path";

const port = 8011;

const config: PlaywrightTestConfig = {
  testDir: "tests/browser",
  // Every test gets a browser context of its own, so its own IndexedDB.
  fullyParallel: true,
  use: {
    baseURL: `http://127.0.0.1:${port}`,
    // Dates are shown in the zone a note was captured in; pin the zone and
    // locale the app captures with, so tests do not depend on the machine.
    timezoneId: "Europe/Brussels",
    locale: "en-GB",
    actionTimeout: 15_000,
    trace: process.env.CI ? "retain-on-failure" : "off",
  },
  // The Notes server, serving the client just built.
  webServer: {
    command: "go run ./apps/notes/server/cmd/server",
    cwd: resolve(__dirname, "..", "..", ".."),
    // Dev mode: every test is its own user, through the a4_dev_user cookie.
    // The database lives in memory, so each run starts empty.
    env: { PORT: String(port), NOTES_STATIC_DIR: resolve(__dirname, "dist", "app"), NOTES_AUTH_MODE: "dev", NOTES_DB_PATH: ":memory:" },
    url: `http://127.0.0.1:${port}/healthz`,
    timeout: 120_000,
    reuseExistingServer: false,
  },
  projects: [{ name: "chromium", use: { browserName: "chromium" } }],
};

export default config;
