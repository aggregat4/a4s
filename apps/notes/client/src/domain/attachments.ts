/**
 * Attachments (notes-spec §11): files a note embeds, named by the SHA-256 of
 * their bytes. A note refers to one with an ordinary Markdown link or image
 * whose target is `attachments/<sha256>.<ext>`. Pure logic.
 */

/** The largest attachment, the server's request limit. */
export const MAX_ATTACHMENT_BYTES = 16 * 1024 * 1024;

/** Image types shown in a note; the server shows the same ones inline. */
const IMAGE_TYPES: Record<string, string> = {
  "image/png": "png",
  "image/jpeg": "jpg",
  "image/gif": "gif",
  "image/webp": "webp",
  "image/avif": "avif",
};

const REFERENCE = /\]\(attachments\/([0-9a-f]{64})(?:\.[a-z0-9]{1,10})?\)/g;

/** The hashes of the attachments a note's text refers to, each once, in order. */
export function attachmentHashes(text: string): string[] {
  return [...new Set(Array.from(text.matchAll(REFERENCE), (m) => m[1]))];
}

/** The SHA-256 of some bytes, in lower-case hex. */
export async function sha256Hex(bytes: ArrayBuffer): Promise<string> {
  const digest = new Uint8Array(await crypto.subtle.digest("SHA-256", bytes));
  return Array.from(digest, (b) => b.toString(16).padStart(2, "0")).join("");
}

export function isImage(type: string): boolean {
  return type in IMAGE_TYPES;
}

/**
 * The extension an attachment's reference gets: the usual one of an image
 * type, else the file name's, lower case; "" for neither.
 */
function attachmentExtension(type: string, name: string): string {
  if (IMAGE_TYPES[type]) return IMAGE_TYPES[type];
  const ext = /\.([A-Za-z0-9]{1,10})$/.exec(name)?.[1];
  return ext ? ext.toLowerCase() : "";
}

/**
 * The Markdown that embeds an attachment: an image for an image type, a
 * link for any other. The label defaults to the file name, without its
 * extension for an image.
 */
export function attachmentReference(hash: string, type: string, name: string, label?: string): string {
  const ext = attachmentExtension(type, name);
  const target = `attachments/${hash}${ext ? `.${ext}` : ""}`;
  // Brackets would end the label early.
  const text = (label ?? (isImage(type) ? name.replace(/\.[^.]*$/, "") : name)).replace(/[[\]]/g, "");
  return isImage(type) ? `![${text}](${target})` : `[${text}](${target})`;
}

/** Whether a Markdown target is an attachment reference. */
export function isAttachmentTarget(target: string): boolean {
  return /^attachments\/[0-9a-f]{64}(?:\.[a-z0-9]{1,10})?$/.test(target);
}
