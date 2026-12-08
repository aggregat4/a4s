/**
 * Light or dark (notes-spec §9): the page follows the system's color
 * scheme, unless this device chose one in Settings. The choice is kept in
 * localStorage, so every tab of the device shares it and applies it before
 * the app shows.
 */

export type Appearance = "system" | "light" | "dark";

const KEY = "a4-notes-appearance";

/**
 * The browser's bar, as the page's --color-background in
 * web/styles/tokens.css: iOS fades the bar's color into the page, so any
 * other color shows as a band over the top of it.
 */
const BAR_COLORS = { light: "#f5f5f5", dark: "#1a1a1a" };

export function appearance(): Appearance {
  const stored = localStorage.getItem(KEY);
  return stored === "light" || stored === "dark" ? stored : "system";
}

export function setAppearance(choice: Appearance): void {
  if (choice === "system") localStorage.removeItem(KEY);
  else localStorage.setItem(KEY, choice);
  applyAppearance();
}

/** Shows the page in the device's choice, and keeps it when another tab changes it. */
export function applyAppearance(): void {
  const choice = appearance();
  const root = document.documentElement;
  if (choice === "system") delete root.dataset.theme;
  else root.dataset.theme = choice;
  for (const meta of document.querySelectorAll<HTMLMetaElement>('meta[name="theme-color"]')) {
    const scheme = meta.media.includes("dark") ? "dark" : "light";
    meta.content = BAR_COLORS[choice === "system" ? scheme : choice];
  }
}

/** Applies a choice made in another tab. */
export function followOtherTabs(): void {
  addEventListener("storage", (event) => {
    if (event.key === KEY || event.key === null) applyAppearance();
  });
}
