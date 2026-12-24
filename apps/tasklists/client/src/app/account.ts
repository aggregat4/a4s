/** The header that tells the server whose lists a request is about. */
export const ACCOUNT_HEADER = "Tasklists-Account";

const ACCOUNT_COOKIE = "tasklists_account";

/**
 * The account that last signed in, from the cookie the server sets with the
 * page. It is empty when nobody signed in on this browser yet.
 */
export function currentAccount(cookies: string = document.cookie) {
  const prefix = `${ACCOUNT_COOKIE}=`;
  const cookie = cookies.split("; ").find((entry) => entry.startsWith(prefix));
  return cookie?.slice(prefix.length) ?? "";
}
