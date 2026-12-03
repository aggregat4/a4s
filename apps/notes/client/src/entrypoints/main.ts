/**
 * Starts the Notes app: opens the database, reads the note rows, and shows
 * the app. Each page load is one session with an actor id of its own.
 */

import { NotesModel } from "../app/notes-model.js";
import { Session } from "../app/session.js";
import { TabChannel } from "../app/tab-channel.js";
import { guessDevice } from "../domain/capture.js";
import { NoteStore } from "../storage/note-store.js";
import "../ui/components/app-shell.js";
import type { NotesAppElement } from "../ui/components/app-shell.js";

async function start(): Promise<void> {
  const store = await NoteStore.open();
  const channel = new TabChannel();
  const model = new NotesModel(store);
  const session = new Session(store, {
    onSaved: (rows) => {
      // This tab's lists first, then the other tabs.
      model.apply(rows);
      channel.announce(rows.map((r) => r.noteId));
    },
  });
  await store.rederiveStale();
  await model.load();
  let device = await store.meta<string>("device");
  if (!device) {
    device = guessDevice(navigator.userAgent, navigator.maxTouchPoints);
    await store.setMeta("device", device);
  }

  const app = document.createElement("a4-notes-app") as NotesAppElement;
  app.setup({ session, store, model, device });
  channel.onSaved((noteIds) => void app.othersSaved(noteIds));
  document.body.replaceChildren(app);
}

start().catch((err: unknown) => {
  console.error(err);
  const message = document.createElement("p");
  message.className = "start-error";
  message.setAttribute("role", "alert");
  message.textContent = "Notes could not open its storage on this device. Reload the page to try again.";
  document.body.replaceChildren(message);
});
