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

/** How an attachment that is not an embedded image is previewed in its box (notes-spec §11). */
export type PreviewKind = "audio" | "video" | "svg" | "text";

/** What a file's box previews: a URL to play or show, or the text. */
export type FilePreview = { kind: Exclude<PreviewKind, "text">; url: string } | { kind: "text"; text: string };

/** Files the browser plays or shows by itself, by extension, with the type to play them as. */
const PREVIEWS: Record<string, { kind: PreviewKind; type: string }> = {
  m4a: { kind: "audio", type: "audio/mp4" },
  mp3: { kind: "audio", type: "audio/mpeg" },
  aac: { kind: "audio", type: "audio/aac" },
  wav: { kind: "audio", type: "audio/wav" },
  ogg: { kind: "audio", type: "audio/ogg" },
  oga: { kind: "audio", type: "audio/ogg" },
  opus: { kind: "audio", type: "audio/ogg" },
  mp4: { kind: "video", type: "video/mp4" },
  m4v: { kind: "video", type: "video/mp4" },
  mov: { kind: "video", type: "video/quicktime" },
  webm: { kind: "video", type: "video/webm" },
  svg: { kind: "svg", type: "image/svg+xml" },
  txt: { kind: "text", type: "text/plain" },
  text: { kind: "text", type: "text/plain" },
  md: { kind: "text", type: "text/markdown" },
  markdown: { kind: "text", type: "text/markdown" },
  csv: { kind: "text", type: "text/csv" },
  tsv: { kind: "text", type: "text/tab-separated-values" },
  json: { kind: "text", type: "application/json" },
  log: { kind: "text", type: "text/plain" },
};

/**
 * How a file is previewed, and the type to give its bytes: by its
 * extension, else by the type it was stored with; null for files that stay
 * a box, such as PDFs.
 */
export function preview(extension: string, storedType: string): { kind: PreviewKind; type: string } | null {
  const byExtension = PREVIEWS[extension.toLowerCase()];
  if (byExtension) return byExtension;
  if (extension !== "") return null;
  const type = storedType.split(";")[0].trim().toLowerCase();
  if (type === "image/svg+xml") return { kind: "svg", type };
  if (type.startsWith("audio/")) return { kind: "audio", type };
  if (type.startsWith("video/")) return { kind: "video", type };
  if (type.startsWith("text/") || type === "application/json") return { kind: "text", type };
  return null;
}
