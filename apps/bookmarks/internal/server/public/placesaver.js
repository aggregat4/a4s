// Saves the reader's place in an article or a PDF, and finds out when another
// device has moved it.

/** A request without an answer must not keep later places from being saved. */
const SAVE_TIMEOUT_MS = 10_000;

/**
 * @param {string} article the id of the article
 * @param {number} savedPosition the position that the server has
 * @param {(position: number) => void} onMoved called when another device has
 *   moved the place
 * @returns {(position: number, options?: { now: boolean }) => void} saves a new
 *   position, after a moment or now
 */
export function placeSaver(article, savedPosition, onMoved) {
  const positionUrl = `/articles/${article}/position`;
  const saveStatus = document.querySelector(".savestatus");
  let position = savedPosition;
  let unsaved = false;
  let saving = false;
  let saveTimer;

  function send() {
    return fetch(positionUrl, {
      method: "POST",
      body: new URLSearchParams({ position }),
      keepalive: true, // the page may be closing
      redirect: "manual", // to the sign-in page, when the session has ended
      signal: AbortSignal.timeout(SAVE_TIMEOUT_MS),
    });
  }

  /**
   * Saves the place, and again if it has changed in the meantime. There is only
   * one request at a time: one that is overtaken would bring an older place back.
   */
  async function save() {
    clearTimeout(saveTimer);
    if (saving) return;
    saving = true;
    try {
      while (unsaved) {
        const sent = position;
        const response = await send();
        if (!response.ok) throw new Error(`the server answered ${response.status}`);
        savedPosition = sent;
        unsaved = sent !== position;
      }
      saveStatus.textContent = "";
    } catch {
      saveStatus.textContent = "Place not saved";
    } finally {
      saving = false;
    }
  }

  /** Saves the place of a page that may be closing, which cannot wait. */
  function saveNow() {
    if (saving) send().catch(() => {}); // save() reports it
    else save();
  }

  /** Goes to the place that another device has saved in the meantime. */
  async function refresh() {
    if (unsaved) {
      await save();
      return;
    }
    try {
      const response = await fetch(positionUrl, { redirect: "manual" });
      if (!response.ok) return;
      const { position: latest } = await response.json();
      if (unsaved || latest === savedPosition) return;
      savedPosition = latest;
      position = latest;
      onMoved(latest);
    } catch {
      // Offline. The next place that cannot be saved is reported.
    }
  }

  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "visible") refresh();
    else if (unsaved) saveNow();
  });
  addEventListener("pageshow", (event) => {
    if (event.persisted) refresh();
  });
  addEventListener("online", () => {
    if (unsaved) save();
  });

  return (next, { now = false } = {}) => {
    position = next;
    unsaved = true;
    // Holding down a key moves through many paragraphs.
    clearTimeout(saveTimer);
    if (now) save();
    else saveTimer = setTimeout(save, 300);
  };
}
