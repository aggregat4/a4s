import type { PlaywrightTestConfig } from "@playwright/test";

const baseURL = "http://localhost:8130";

const config: PlaywrightTestConfig = {
  testDir: ".",
  fullyParallel: true,
  use: {
    baseURL,
    actionTimeout: 15_000,
    trace: process.env.CI ? "retain-on-failure" : "off",
  },
  webServer: {
    command: "node start-server.mjs",
    url: `${baseURL}/status`,
    timeout: 120_000,
    reuseExistingServer: false,
    // Lets the script stop the server and delete its files.
    gracefulShutdown: { signal: "SIGTERM", timeout: 5_000 },
  },
  projects: [
    { name: "chromium", use: { browserName: "chromium" } },
    { name: "firefox", use: { browserName: "firefox" } },
    {
      name: "mobile-webkit",
      use: { browserName: "webkit", viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true },
    },
  ],
};

export default config;
