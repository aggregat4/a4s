/**
 * The attachments this device has, for the page to show and open
 * (notes-spec §11). Images are shown from object URLs of the stored bytes,
 * so they show offline. An attachment the device does not have is asked of
 * the server first.
 */

import { isImage, preview, type FilePreview } from "../domain/attachments.js";
import type { AttachmentRecord, NoteStore } from "../storage/note-store.js";

export class AttachmentFiles {
  /** Object URLs of images, made once per page. */
  private readonly urls = new Map<string, string>();
  private readonly listeners = new Set<(hash: string) => void>();

  constructor(
    private readonly store: NoteStore,
    /** Fetches an attachment from the server into the store. */
    private readonly fetchFromServer: (hash: string) => Promise<boolean>,
  ) {}

  /**
   * The URL to show an image from, or null when this device does not have
   * it and the server could not give it, or when it is not an image.
   */
  async imageUrl(hash: string): Promise<string | null> {
    const cached = this.urls.get(hash);
    if (cached) return cached;
    const file = await this.file(hash);
    if (!file || !isImage(file.type)) return null;
    const url = this.urls.get(hash) ?? URL.createObjectURL(new Blob([file.bytes], { type: file.type }));
    this.urls.set(hash, url);
    return url;
  }

  /**
   * The preview of a file that is not an embedded image (notes-spec §11),
   * or null when it has none or neither this device nor the server has it.
   * Media and SVG get an object URL of the stored bytes, typed by the
   * extension, so they play and show offline; an SVG is only ever shown as
   * an image, where its scripts never run. Text is decoded as UTF-8.
   */
  async preview(hash: string, extension: string): Promise<FilePreview | null> {
    const kept = await this.info(hash);
    const how = preview(extension, kept?.type ?? "");
    if (!how) return null;
    const file = await this.file(hash);
    if (!file) return null;
    if (how.kind === "text") return { kind: "text", text: new TextDecoder().decode(file.bytes) };
    const key = `${hash}:${how.type}`;
    const url = this.urls.get(key) ?? URL.createObjectURL(new Blob([file.bytes], { type: how.type }));
    this.urls.set(key, url);
    return { kind: how.kind, url };
  }

  /** The type and size of an attachment this device has; null when it does not have it. */
  async info(hash: string): Promise<{ type: string; size: number } | null> {
    const kept = await this.store.attachment(hash);
    return kept ? { type: kept.type, size: kept.bytes.byteLength } : null;
  }

  /** An attachment, from this device or else from the server; undefined when neither has it. */
  async file(hash: string): Promise<AttachmentRecord | undefined> {
    const kept = await this.store.attachment(hash);
    if (kept) return kept;
    await this.fetchFromServer(hash);
    return this.store.attachment(hash);
  }

  /**
   * Saves an attachment to the device's files under `name`. It is never
   * opened as a page: an uploaded HTML file would run in the app's origin.
   */
  async download(hash: string, name: string): Promise<boolean> {
    const file = await this.file(hash);
    if (!file) return false;
    const url = URL.createObjectURL(new Blob([file.bytes], { type: file.type }));
    const link = document.createElement("a");
    link.href = url;
    link.download = name;
    link.click();
    setTimeout(() => URL.revokeObjectURL(url), 60_000);
    return true;
  }

  /** Called once an attachment has come from the server. */
  arrived(hash: string): void {
    for (const l of this.listeners) l(hash);
  }

  onArrive(listener: (hash: string) => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }
}
