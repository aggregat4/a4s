/**
 * Which release this app was built from, and which the server runs. A
 * device keeps the app it loaded until a new one is installed (notes-spec
 * §5.6), so the two can differ for a while after a release.
 */

/** Set by the release build (tools/build/esbuild.mjs); absent where the code runs unbundled, as in unit tests. */
declare const __APP_VERSION__: string | undefined;

/** The release this app was built from, or "dev" for a build that is not a release. */
export const APP_VERSION: string = typeof __APP_VERSION__ === "string" && __APP_VERSION__.length > 0 ? __APP_VERSION__ : "dev";

/** The release the server runs, from its `/version`; null when it cannot be asked, as offline. */
export async function serverVersion(): Promise<string | null> {
  try {
    const response = await fetch("/version", { headers: { Accept: "application/json" } });
    if (!response.ok) return null;
    const body = (await response.json()) as { version?: unknown };
    return typeof body.version === "string" && body.version.length > 0 ? body.version : null;
  } catch {
    return null;
  }
}
