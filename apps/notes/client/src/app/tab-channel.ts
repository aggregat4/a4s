/**
 * Tells the other tabs of this browser which notes a tab saved, so they can
 * merge them from the database (notes-spec §5.3). Nothing depends on the
 * messages for correctness: a tab that misses one shows older text until it
 * refreshes the note, and its own edits still merge into the stored state.
 */
export class TabChannel {
  private readonly channel: BroadcastChannel;

  constructor(name = "a4-notes") {
    this.channel = new BroadcastChannel(name);
  }

  announce(noteIds: string[]): void {
    if (noteIds.length > 0) this.channel.postMessage({ type: "notes-saved", noteIds });
  }

  onSaved(listener: (noteIds: string[]) => void): void {
    this.channel.addEventListener("message", (e: MessageEvent) => {
      const data = e.data as { type?: string; noteIds?: unknown };
      if (data?.type === "notes-saved" && Array.isArray(data.noteIds)) {
        listener(data.noteIds.filter((id): id is string => typeof id === "string"));
      }
    });
  }

  close(): void {
    this.channel.close();
  }
}
