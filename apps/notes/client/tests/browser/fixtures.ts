/**
 * Every browser test is a user of its own on the dev-mode server, which
 * takes the user from the a4_dev_user cookie, so tests share no server data
 * and run in parallel (notes-spec §14).
 */

import { test as base, expect, type BrowserContext, type Page } from "@playwright/test";

type Cookie = { name: string; value: string; domain: string; path: string; expires: number; httpOnly: boolean; secure: boolean; sameSite: "Lax" };

type Fixtures = {
  /** The cookie that signs in as this test's user. */
  userCookie: Cookie;
  /**
   * Opens another device of the test's user: a browser of its own, with its
   * own database. A device opened signed out signs in with `userCookie`.
   */
  newDevice: (options?: { signedIn?: boolean }) => Promise<Page>;
};

export const test = base.extend<Fixtures>({
  userCookie: async ({ baseURL }, use, testInfo) => {
    await use({
      name: "a4_dev_user",
      value: `e2e-${testInfo.testId}-${testInfo.repeatEachIndex}-${testInfo.retry}`,
      domain: new URL(baseURL!).hostname,
      path: "/",
      expires: -1,
      httpOnly: false,
      secure: false,
      sameSite: "Lax",
    });
  },
  storageState: async ({ userCookie }, use) => {
    await use({ cookies: [userCookie], origins: [] });
  },
  newDevice: async ({ browser, baseURL, timezoneId, locale, userCookie }, use) => {
    const contexts: BrowserContext[] = [];
    await use(async ({ signedIn = true } = {}) => {
      const context = await browser.newContext({ baseURL, timezoneId, locale, storageState: { cookies: signedIn ? [userCookie] : [], origins: [] } });
      contexts.push(context);
      return context.newPage();
    });
    await Promise.all(contexts.map((c) => c.close()));
  },
});

export { expect };
export type { Page };
