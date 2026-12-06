/**
 * Starts the Notes app: opens the database, reads the note rows, shows the
 * app and starts syncing. Each page load is one session with an actor id of
 * its own.
 */

import { signInAgain, signOut } from "../app/account.js";
import { applyAppearance, followOtherTabs } from "../app/appearance.js";
import { AttachmentFiles } from "../app/attachment-files.js";
import { needsHomeScreenHint } from "../app/install.js";
import { NotesModel } from "../app/notes-model.js";
import { Session } from "../app/session.js";
import { makeSharedNotes } from "../app/shared-notes.js";
import { SyncEngine } from "../app/sync.js";
import { TabChannel } from "../app/tab-channel.js";
import { guessDevice } from "../domain/capture.js";
import { NoteStore } from "../storage/note-store.js";
import "../ui/components/app-shell.js";
import type { NotesAppElement } from "../ui/components/app-shell.js";

// Light or dark before anything shows (notes-spec §9).
applyAppearance();
followOtherTabs();

async function start(): Promise<void> {
  const store = await NoteStore.open();
  const channel = new TabChannel();
  const model = new NotesModel(store);
  const app = document.createElement("a4-notes-app") as NotesAppElement;
  const session = new Session(store, {
    onSaved: (rows) => {
      // This tab's lists first, then the other tabs and the server.
      model.apply(rows);
      channel.announce(rows.map((r) => r.noteId));
      sync.localSaved();
    },
  });
  // This session's actor id names its pull cursor on the server (§5.1).
  const sync = new SyncEngine({
    store,
    clientId: session.actorId,
    onRemote: (rows) => {
      void app.synced(rows);
      channel.announce(rows.map((r) => r.noteId));
    },
    onStatus: (status) => app.syncStatus(status),
    restorePurged: (asked) => session.restorePurged(asked),
    onAttachment: (hash) => files.arrived(hash),
  });
  const files = new AttachmentFiles(store, (hash) => sync.fetchAttachment(hash));
  await store.rederiveStale();
  await model.load();
  let device = await store.meta<string>("device");
  if (!device) {
    device = guessDevice(navigator.userAgent, navigator.maxTouchPoints);
    await store.setMeta("device", device);
  }

  // What other apps shared since the app last started (notes-spec §8),
  // before the app shows the note a share opens it at.
  await makeSharedNotes(session, device);

  // Asked at every start-up (notes-spec §5.3); the result is kept for settings.
  void navigator.storage
    ?.persist?.()
    .then((granted) => store.setMeta("storagePersisted", granted))
    .catch(() => undefined);

  const standalone = matchMedia("(display-mode: standalone)").matches || (navigator as { standalone?: boolean }).standalone === true;
  const homeScreenHint =
    needsHomeScreenHint({ userAgent: navigator.userAgent, maxTouchPoints: navigator.maxTouchPoints, standalone }) &&
    (await store.meta<boolean>(HINT_DISMISSED)) !== true;

  app.setup({
    session,
    model,
    device,
    homeScreenHint,
    dismissHomeScreenHint: () => void store.setMeta(HINT_DISMISSED, true),
    settings: {
      sync,
      device,
      storagePersisted: () => store.meta<boolean>("storagePersisted"),
      signOut,
    },
    signInAgain: () => void signInAgain(),
    files,
  });
  channel.onSaved((noteIds) => void app.othersSaved(noteIds));
  document.body.replaceChildren(app);
  sync.start();

  // The app shell for offline use (notes-spec §5.6).
  if ("serviceWorker" in navigator) {
    navigator.serviceWorker.register("/sw.js").catch((err: unknown) => console.error("service worker not registered", err));
  }
}

const HINT_DISMISSED = "homeScreenHintDismissed";

start().catch((err: unknown) => {
  console.error(err);
  const message = document.createElement("p");
  message.className = "start-error";
  message.setAttribute("role", "alert");
  message.textContent = "Notes could not open its storage on this device. Reload the page to try again.";
  document.body.replaceChildren(message);
});
