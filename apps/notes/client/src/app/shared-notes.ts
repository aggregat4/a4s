/**
 * Notes made from what other apps shared (notes-spec §8): the service
 * worker keeps each share, and the app makes its note when it starts.
 */

import { attachmentReference, MAX_ATTACHMENT_BYTES, sha256Hex } from "../domain/attachments.js";
import { captureMetadata, sharedText } from "../domain/capture.js";
import { dropShare, waitingShares, type Share } from "../storage/shares.js";
import type { Session } from "./session.js";

/**
 * Makes a note, with `source: share`, of every share waiting, oldest first,
 * then lets the share go. A share whose note exists already, saved before
 * the app stopped, is only let go, so each share makes one note.
 */
export async function makeSharedNotes(session: Session, device: string): Promise<void> {
  for (const share of await waitingShares()) {
    if (!(await session.store.row(share.noteId))) await makeNote(session, device, share);
    await dropShare(share.noteId);
  }
}

async function makeNote(session: Session, device: string, share: Share): Promise<void> {
  const attachments = [];
  const lines: string[] = [];
  for (const file of share.files) {
    const name = file.name || "Shared file";
    if (file.bytes.byteLength > MAX_ATTACHMENT_BYTES) {
      lines.push(`${name} was not added: it is larger than 16 MB.`);
      continue;
    }
    const hash = await sha256Hex(file.bytes);
    attachments.push({ hash, type: file.type, bytes: file.bytes });
    lines.push(attachmentReference(hash, file.type, name));
  }
  const metadata = captureMetadata({ now: new Date(share.sharedAt), device, context: "share", source: "share" });
  await session.createNote(metadata, sharedText(share, lines), attachments, share.noteId);
}
