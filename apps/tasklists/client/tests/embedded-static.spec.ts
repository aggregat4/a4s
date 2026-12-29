import { test, expect } from "./fixtures";

test("embedded static mode serves html, css, and js assets", async ({
  page,
  request,
}) => {
  const indexResponse = await request.get("/");
  expect(indexResponse.status()).toBe(200);
  expect(indexResponse.headers()["content-type"]).toContain("text/html");
  const indexBody = await indexResponse.text();
  expect(indexBody).toContain("<!doctype html>");

  // The script's address changes with its content, so that a service worker of
  // an earlier release does not answer with its old script.
  expect(indexBody).toMatch(/src="\.\/entrypoints\/app\.js\?v=[0-9a-f]{16}"/);

  const cssResponse = await request.get("/styles.css");
  expect(cssResponse.status()).toBe(200);
  expect(cssResponse.headers()["content-type"]).toContain("text/css");
  const cssBody = await cssResponse.text();
  expect(cssBody).toContain("--space-xs");
  expect(cssBody).not.toContain("<!doctype html>");

  const appJsResponse = await request.get("/entrypoints/app.js");
  expect(appJsResponse.status()).toBe(200);
  expect(appJsResponse.headers()["content-type"]).toContain("javascript");
  const appJsBody = await appJsResponse.text();
  expect(appJsBody.length).toBeGreaterThan(0);
  expect(appJsBody).toContain("bootstrapListsApp");
  expect(appJsBody).not.toContain("<!doctype html>");

  await page.goto("/?resetStorage=1");
  await expect(page.locator("[data-role='lists-app']")).toBeVisible();
});

test("embedded static mode returns 404 for invalid routes", async ({
  request,
}) => {
  const response = await request.get("/lists/inbox");
  expect(response.status()).toBe(404);
});
