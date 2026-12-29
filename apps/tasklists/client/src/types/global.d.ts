interface TrustedTypesRules {
  createHTML(markup: string): string;
  createScriptURL(url: string): string;
}

interface Window {
  listsApp?: HTMLElement | null;
  // Missing in browsers without Trusted Types. A policy really returns
  // objects, which only the DOM's own setters and functions accept; TypeScript
  // declares those as taking strings.
  trustedTypes?: {
    createPolicy(name: string, rules: Partial<TrustedTypesRules>): TrustedTypesRules;
  };
}

// Injected by esbuild at build time (see tools/build/esbuild.mjs). Falls back
// to "dev" when the placeholder is left untouched, e.g. in unit tests.
declare const __APP_VERSION__: string;
