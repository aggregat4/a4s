import { expect, test } from "./fixtures";

const works = [
  ["Picker Church of the Light", "1989", "光の教会\nIbaraki Kasugaoka Church"],
  ["Picker Ryūō Station", "2008", "竜王駅"],
  ["Picker Water Temple", "1991", "本福寺"],
  // Enough to need scrolling.
  ...Array.from({ length: 30 }, (_, i) => [`Picker House ${i + 1}`, "2001", ""]),
];

test("a curator searches for the entry of a link", async ({ page }) => {
  for (const [title, year, aliases] of works) {
    const response = await page.request.post("/curate/entries", { form: { title: title!, year: year!, aliases: aliases! } });
    expect(response.ok()).toBe(true);
  }
  await page.goto("/curate");
  await page.getByText("Add a proposal by hand").click();
  const form = page.locator("form[action='/curate/proposals']");
  await form.getByLabel("Link").fill("https://example.org/picker");
  const entry = form.getByRole("combobox", { name: "Entry" });
  const options = form.getByRole("option");

  // The whole list scrolls within itself.
  await entry.click();
  expect(await options.count()).toBeGreaterThan(30);
  const list = form.getByRole("listbox");
  expect(await list.evaluate((element) => element.scrollHeight > element.clientHeight)).toBe(true);
  await entry.press("ArrowUp");
  await expect(options.last()).toBeInViewport();
  await expect(options.last()).toHaveAttribute("aria-selected", "true");

  // Words in any order, without accents, and the other names.
  await entry.fill("light picker 1989");
  await expect(options).toHaveText(["Picker Church of the Light (1989)"]);
  await entry.fill("picker ryuo");
  await expect(options).toHaveText(["Picker Ryūō Station (2008)"]);
  await entry.fill("本福寺");
  await expect(options).toHaveText(["Picker Water Temple (1991) 本福寺"]);
  await entry.fill("nothing like this");
  await expect(form.getByText("No entry matches.")).toBeVisible();

  // What was not chosen is dropped.
  await entry.press("Tab");
  await expect(entry).toHaveValue("");
  await expect(list).toBeHidden();

  // With the keyboard, without sending the form.
  await entry.fill("picker church");
  await entry.press("Enter");
  await expect(entry).toHaveValue("Picker Church of the Light (1989)");
  await expect(list).toBeHidden();
  await entry.fill("water");
  await entry.press("Escape");
  await expect(entry).toHaveValue("Picker Church of the Light (1989)");

  // With the mouse, and the proposal gets that entry.
  await entry.fill("picker temple");
  await options.first().click();
  await expect(entry).toHaveValue("Picker Water Temple (1991)");
  await form.getByRole("button", { name: "Add proposal" }).click();
  const card = page.getByRole("article").filter({ has: page.getByRole("link", { name: "example.org" }) });
  const proposed = card.getByRole("combobox", { name: "Entry" });
  await expect(proposed).toHaveValue("Picker Water Temple (1991)");

  // It opens at the entry chosen.
  await proposed.click();
  await expect(card.getByRole("option", { selected: true })).toHaveText("Picker Water Temple (1991)");
  await proposed.press("Escape");

  await page.setViewportSize({ width: 375, height: 812 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(375);
  await card.getByRole("button", { name: "Approve", exact: true }).click();
  await expect(card).toHaveCount(0);
});

test("an entry to merge into is required", async ({ page }) => {
  const response = await page.request.post("/curate/entries", { form: { title: "Picker duplicate" } });
  await page.goto(response.url());
  await page.getByText("Merge into another entry").click();
  const into = page.getByRole("combobox", { name: "Merge into" });
  await page.getByRole("button", { name: "Merge entry" }).click();
  await expect(into).toBeFocused();
  await expect(page).toHaveURL(response.url());
});

test.describe("without scripts", () => {
  test.use({ javaScriptEnabled: false });
  test("an entry is chosen from a plain list", async ({ page }) => {
    await page.request.post("/curate/entries", { form: { title: "Picker in plain sight" } });
    await page.goto("/curate");
    await page.getByText("Add a proposal by hand").click();
    await page.locator("form[action='/curate/proposals'] select").selectOption("Picker in plain sight");
  });
});
