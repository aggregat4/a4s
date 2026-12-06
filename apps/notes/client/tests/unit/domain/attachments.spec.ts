import test from "node:test";
import assert from "node:assert/strict";
import { preview } from "../../../src/domain/attachments.js";

test("audio, video, SVG and text files get a preview, by extension, with the type to play them as", () => {
  assert.deepEqual(preview("m4a", "application/octet-stream"), { kind: "audio", type: "audio/mp4" });
  assert.deepEqual(preview("MOV", ""), { kind: "video", type: "video/quicktime" });
  assert.deepEqual(preview("svg", "image/svg+xml"), { kind: "svg", type: "image/svg+xml" });
  assert.deepEqual(preview("csv", "text/csv"), { kind: "text", type: "text/csv" });
  assert.equal(preview("log", "")?.kind, "text");
});

test("PDFs, office documents and archives stay a box", () => {
  for (const ext of ["pdf", "docx", "zip", "html"]) assert.equal(preview(ext, "text/html"), null, ext);
});

test("a file without an extension is previewed by the type it was stored with", () => {
  assert.deepEqual(preview("", "text/plain; charset=utf-8"), { kind: "text", type: "text/plain" });
  assert.deepEqual(preview("", "audio/mpeg"), { kind: "audio", type: "audio/mpeg" });
  assert.equal(preview("", "text/html")?.kind, "text");
  assert.equal(preview("", "application/pdf"), null);
});
