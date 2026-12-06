/**
 * Share tokens (notes-spec §8, §12): each lets the iOS Shortcut on one
 * device send shared items to the server, which makes them notes. Only a
 * signed-in user can make, list or revoke them.
 */

export type ShareToken = {
  id: string;
  /** The device the Shortcut runs on; its notes record it. */
  label: string;
  timeZone: string;
  createdAt: string;
  /** "" when never used. */
  lastUsedAt: string;
};

/** Where the Shortcut sends what is shared. */
export function shareAddress(origin = location.origin): string {
  return `${origin}/api/share`;
}

async function answer<T>(response: Response): Promise<T> {
  if (!response.ok) {
    const body = (await response.json().catch(() => null)) as { message?: string } | null;
    throw new Error(body?.message ?? `the server answered ${response.status}`);
  }
  return (await response.json()) as T;
}

export async function shareTokens(): Promise<ShareToken[]> {
  const response = await fetch("/api/share-tokens", { credentials: "same-origin" });
  return (await answer<{ tokens: ShareToken[] }>(response)).tokens;
}

/** Makes a share token; the token itself comes only in this answer. */
export async function createShareToken(label: string, timeZone: string): Promise<ShareToken & { token: string }> {
  const response = await fetch("/api/share-tokens", {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ label, timeZone }),
  });
  return answer(response);
}

export async function revokeShareToken(id: string): Promise<void> {
  const response = await fetch(`/api/share-tokens/${encodeURIComponent(id)}`, { method: "DELETE", credentials: "same-origin" });
  // Revoked already is revoked.
  if (!response.ok && response.status !== 404) await answer(response);
}
