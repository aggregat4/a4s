import { expect, test, type Page } from "@playwright/test";

/** Collects what the Content-Security-Policy, Trusted Types included, blocks. */
async function watchPolicy(page: Page): Promise<string[]> {
  const blocked: string[] = [];
  await page.exposeFunction("reportBlocked", (what: string) => blocked.push(what));
  await page.addInitScript(() => {
    document.addEventListener("securitypolicyviolation", (event) => {
      const { reportBlocked } = window as unknown as { reportBlocked: (what: string) => void };
      reportBlocked(`${event.violatedDirective}: ${event.blockedURI} ${event.sample}`);
    });
  });
  return blocked;
}

test("an account is registered after solving the captcha", async ({ page }, testInfo) => {
  const blocked = await watchPolicy(page);
  await page.goto("/register");
  await page.getByLabel("Email address").fill(`${testInfo.testId}-${testInfo.repeatEachIndex}-${testInfo.retry}@example.org`);
  await page.getByLabel("Password", { exact: true }).fill("a long password");
  await page.getByLabel("Confirm Password").fill("a long password");
  await page.locator("altcha-widget input[type=checkbox]").click();
  await expect(page.locator("altcha-widget input[name=altcha]")).toHaveValue(/.+/);
  await page.getByRole("button", { name: "Create Account" }).click();
  await expect(page.getByText("Registration successful!")).toBeVisible();
  expect(blocked).toEqual([]);
});

test("only the page with the captcha accepts a plain string as markup", async ({ page }) => {
  const setMarkup = () =>
    page.evaluate(() => {
      try {
        document.createElement("div").innerHTML = "<b>markup</b>";
        return "accepted";
      } catch (err) {
        return (err as Error).name;
      }
    });
  await page.goto("/register");
  await expect(page.locator("altcha-widget input[type=checkbox]")).toBeVisible();
  expect(await setMarkup()).toBe("accepted");
  await page.goto("/login");
  expect(await setMarkup()).toBe("TypeError");
});
