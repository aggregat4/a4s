/**
 * The installed app on iOS and iPadOS (notes-spec §5.7). In a Safari tab,
 * Safari may delete a site's storage after 7 days without a visit; an app
 * added to the Home Screen is exempt, so a tab suggests adding it.
 */

export type Platform = { userAgent: string; maxTouchPoints: number; standalone: boolean };

/** Whether this is an iOS or iPadOS browser tab rather than the Home Screen app. */
export function needsHomeScreenHint(p: Platform): boolean {
  if (p.standalone) return false;
  // iPadOS presents itself as a Mac; only its touch screen tells them apart.
  const iPad = /iPad/.test(p.userAgent) || (/Macintosh/.test(p.userAgent) && p.maxTouchPoints > 1);
  return iPad || /iPhone|iPod/.test(p.userAgent);
}
