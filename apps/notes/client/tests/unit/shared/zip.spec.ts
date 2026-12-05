import test from "node:test";
import assert from "node:assert/strict";
import { crc32 } from "node:zlib";
import { zip } from "../../../src/shared/zip.js";

/** Reads the archive from its central directory, as unzip tools do. */
function read(archive: Uint8Array): { path: string; text: string; crc: number; flags: number }[] {
  const view = new DataView(archive.buffer, archive.byteOffset, archive.byteLength);
  const end = archive.length - 22;
  assert.equal(view.getUint32(end, true), 0x06054b50);
  const count = view.getUint16(end + 10, true);
  let at = view.getUint32(end + 16, true);
  const out = [];
  for (let i = 0; i < count; i++) {
    assert.equal(view.getUint32(at, true), 0x02014b50);
    const flags = view.getUint16(at + 8, true);
    const crc = view.getUint32(at + 16, true);
    const size = view.getUint32(at + 20, true);
    const nameLength = view.getUint16(at + 28, true);
    const local = view.getUint32(at + 42, true);
    const path = new TextDecoder().decode(archive.subarray(at + 46, at + 46 + nameLength));
    assert.equal(view.getUint32(local, true), 0x04034b50);
    const dataAt = local + 30 + view.getUint16(local + 26, true) + view.getUint16(local + 28, true);
    const data = archive.subarray(dataAt, dataAt + size);
    out.push({ path, text: new TextDecoder().decode(data), crc, flags });
    assert.equal(crc, crc32(data));
    at += 46 + nameLength + view.getUint16(at + 30, true) + view.getUint16(at + 32, true);
  }
  return out;
}

test("an archive holds every file with its name and content", () => {
  const encode = (s: string) => new TextEncoder().encode(s);
  const archive = zip(
    [
      { path: "Größe 👍.md", data: encode("# Größe\n") },
      { path: ".trash/Old.md", data: encode("") },
    ],
    new Date(2026, 11, 5, 10, 30, 0),
  );
  const files = read(archive);
  assert.deepEqual(
    files.map((f) => [f.path, f.text]),
    [
      ["Größe 👍.md", "# Größe\n"],
      [".trash/Old.md", ""],
    ],
  );
  // Names are marked as UTF-8.
  for (const f of files) assert.equal(f.flags & 0x0800, 0x0800);
});

test("an empty archive is valid", () => {
  assert.deepEqual(read(zip([], new Date(2026, 11, 5))), []);
});
