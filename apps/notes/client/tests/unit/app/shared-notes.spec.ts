import "fake-indexeddb/auto";
import test from "node:test";
import assert from "node:assert/strict";
import { makeSharedNotes } from "../../../src/app/shared-notes.js";
import { Session } from "../../../src/app/session.js";
import { sharedText } from "../../../src/domain/capture.js";
import { newNoteId } from "../../../src/shared/ids.js";
import { NoteStore } from "../../../src/storage/note-store.js";
import { keepShare, waitingShares } from "../../../src/storage/shares.js";

let databases = 0;

test("a shared note has the title, the text and the URL, each once", () => {
  assert.equal(sharedText({ title: "Article", text: "Worth reading", url: "https://example.org/a" }), "Article\nWorth reading\nhttps://example.org/a");
  // Apps send the title again as the text, or the URL in the text.
  assert.equal(sharedText({ title: "Article", text: "Article https://example.org/a", url: "https://example.org/a" }), "Article https://example.org/a");
  assert.equal(sharedText({ title: "", text: "", url: " https://example.org/a " }, ["![photo](attachments/x.jpg)"]), "https://example.org/a\n![photo](attachments/x.jpg)");
});

test("each share makes one note, in the Inbox, recorded as shared, even when the app stopped before letting it go", async () => {
  const store = await NoteStore.open(`notes-shares-${databases++}`);
  const session = new Session(store, { saveDelayMs: 0 });
  const sharedAt = Date.parse("2026-11-25T09:14:00+01:00");
  const photo = new TextEncoder().encode("jpeg bytes").buffer as ArrayBuffer;
  const big = new ArrayBuffer(16 * 1024 * 1024 + 1);
  const share = {
    noteId: newNoteId(sharedAt),
    sharedAt,
    title: "Sunset",
    text: "",
    url: "",
    files: [
      { name: "IMG_1.jpg", type: "image/jpeg", bytes: photo },
      { name: "Tide table.pdf", type: "application/pdf", bytes: photo },
      { name: "Huge.png", type: "image/png", bytes: big },
    ],
  };
  await keepShare(share);
  // The note was saved before, and the share was not let go.
  await makeSharedNotes(session, "phone");
  await keepShare(share);
  await makeSharedNotes(session, "phone");

  const rows = (await store.rows()).filter((r) => r.metadata !== null);
  assert.equal(rows.length, 1);
  const [row] = rows;
  assert.equal(row.noteId, share.noteId);
  assert.match(row.text, /^Sunset\n!\[IMG_1\]\(attachments\/[0-9a-f]{64}\.jpg\)\n\[Tide table\.pdf\]\(attachments\/[0-9a-f]{64}\.pdf\)\nHuge\.png was not added: it is larger than 16 MB\.$/);
  assert.equal(row.metadata?.source, "share");
  assert.equal(row.metadata?.device, "phone");
  assert.equal(Date.parse(row.metadata!.createdAt), sharedAt);
  assert.deepEqual(row.tags, []);
  assert.deepEqual(await waitingShares(), []);
  store.close();
});
