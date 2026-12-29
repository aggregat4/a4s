import type { Page } from "@playwright/test";

/**
 * Composes text with an input method, as for Japanese or Chinese, and presses a
 * key that the input method takes for itself: Enter accepts the text, Escape
 * dismisses the suggestions. The text is still being composed afterwards.
 */
export async function pressWhileComposing(page: Page, text: string, key: "Enter" | "Escape"): Promise<void> {
  const cdp = await page.context().newCDPSession(page);
  const end = text.length;
  await cdp.send("Input.imeSetComposition", { text, selectionStart: end, selectionEnd: end });
  // Browsers report the key code 229 for a key that the input method handles.
  const event = { key, code: key, windowsVirtualKeyCode: 229 };
  await cdp.send("Input.dispatchKeyEvent", { type: "rawKeyDown", ...event });
  await cdp.send("Input.dispatchKeyEvent", { type: "keyUp", ...event });
  await cdp.detach();
}

/** Ends the composition with this text, as the input method does. */
export async function acceptComposition(page: Page, text: string): Promise<void> {
  const cdp = await page.context().newCDPSession(page);
  await cdp.send("Input.insertText", { text });
  await cdp.detach();
}
