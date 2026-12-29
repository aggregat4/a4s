import type { PlaywrightTestConfig } from "@playwright/test";
import baseConfig from "./playwright.config";

const config: PlaywrightTestConfig = {
  ...baseConfig,
  testDir: "tests/cross-browser",
  projects: [
    { name: "firefox-smoke", use: { browserName: "firefox" } },
    {
      name: "mobile-webkit-smoke",
      use: { browserName: "webkit", viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true },
    },
  ],
};

export default config;
