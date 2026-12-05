/**
 * Signing in and out (notes-spec §5.6). Signing in is a page of the server
 * that ends back in the app; signing out keeps every note on the device.
 */

export const signInUrl = "/auth/login";

export async function signOut(): Promise<void> {
  await fetch("/auth/logout", { method: "POST", credentials: "same-origin", redirect: "manual" });
}

/** Signs out, to sign in again with the account this device's notes belong to. */
export async function signInAgain(): Promise<void> {
  await signOut();
  location.assign(signInUrl);
}
