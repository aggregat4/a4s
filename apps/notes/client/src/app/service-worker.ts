/** The app shell for offline use (notes-spec §5.6). */

declare global {
  interface Window {
    /**
     * Missing in browsers without Trusted Types. A policy really returns
     * objects, which only the DOM's own functions accept; TypeScript declares
     * those as taking strings.
     */
    trustedTypes?: {
      createPolicy(name: string, rules: { createScriptURL: (url: string) => string }): { createScriptURL: (url: string) => string };
    };
  }
}

const SCRIPT_URL = "/sw.js";

export function registerServiceWorker(): void {
  if (!("serviceWorker" in navigator)) return;
  // The server allows no plain string as a script's address (Trusted Types).
  // The policy only ever gives this one.
  const policy = window.trustedTypes?.createPolicy("service-worker", { createScriptURL: () => SCRIPT_URL });
  navigator.serviceWorker
    .register(policy?.createScriptURL("") ?? SCRIPT_URL)
    .catch((err: unknown) => console.error("service worker not registered", err));
}
