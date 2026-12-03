import type { PlaywrightTestConfig } from "@playwright/test";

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
  // Milestone 1 is a local app: the built files are served as they are.
  webServer: {
    command: `pnpm exec http-server dist/app -p ${port} -a 127.0.0.1 -c-1 --silent`,
    url: `http://127.0.0.1:${port}`,
    reuseExistingServer: false,
  },
  projects: [{ name: "chromium", use: { browserName: "chromium" } }],
};

export default config;
