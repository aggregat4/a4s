import type { PlaywrightTestConfig } from "@playwright/test";

const port = 8140;
const baseURL = `http://localhost:${port}`;
const phone = { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true };

const config: PlaywrightTestConfig = {
  testDir: ".",
  fullyParallel: true,
  use: {
    baseURL,
    actionTimeout: 15_000,
    trace: process.env.CI ? "retain-on-failure" : "off",
  },
  webServer: {
    // Built first, because "go run" does not pass on the signal to stop.
    command: "go build -o test-results/server ./server && exec ./test-results/server",
    env: { PORT: String(port) },
    url: `${baseURL}/healthz`,
    timeout: 120_000,
    reuseExistingServer: false,
    // Lets the server delete its files.
    gracefulShutdown: { signal: "SIGTERM", timeout: 5_000 },
  },
  projects: [
    { name: "chromium", use: { browserName: "chromium" } },
    { name: "phone", use: { browserName: "chromium", ...phone } },
    { name: "firefox", use: { browserName: "firefox" } },
    { name: "mobile-webkit", use: { browserName: "webkit", ...phone } },
  ],
};

export default config;
