// Makes PDFs for the tests of their page.

/** A red square as JPEG 2000, which PDF.js decodes with WebAssembly. */
const RED_JPX = "AAAADGpQICANCocKAAAAFGZ0eXBqcDIgAAAAAGpwMiAAAAAtanAyaAAAABZpaGRyAAAAIAAAACAAAwcHAAAAAAAPY29scgEAAAAAABAAAACzanAyY/9P/1EALwAAAAAAIAAAACAAAAAAAAAAAAAAACAAAAAgAAAAAAAAAAAAAwcBAQcBAQcBAf9SAAwAAAABAAUEBAAB/1wAE0BASEhQSEhQSEhQSEhQSEhQ/2QAJQABQ3JlYXRlZCBieSBPcGVuSlBFRyB2ZXJzaW9uIDIuNS40/5AACgAAAAAALAAB/5PPtAgET8+0CAifz7QICJ+AgICAgICAgICAgICAgID/2Q==";

export interface PdfOptions {
  /** Points; the default is A4. */
  size?: [width: number, height: number];
  /** Adds a link on the first page to this page. */
  linkTo?: number;
  /** Shows a red image on the first page. */
  image?: boolean;
}

/** A PDF in base64. Its pages say "This is page 1" and so on, in a font that is not part of the file. */
export function pdf(pageCount: number, { size = [595, 842], linkTo, image = false }: PdfOptions = {}): string {
  const objects: Buffer[] = [];
  const add = (content: string | Buffer) => objects.push(Buffer.from(content)); // returns the object's number
  const stream = (dictionary: string, data: Buffer) =>
    Buffer.concat([Buffer.from(`<< ${dictionary} /Length ${data.length} >>\nstream\n`), data, Buffer.from("\nendstream")]);

  add("<< /Type /Catalog /Pages 2 0 R >>");
  add(""); // the list of pages, which is known at the end
  add("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>");
  add(
    stream(
      "/Type /XObject /Subtype /Image /Width 32 /Height 32 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /JPXDecode",
      Buffer.from(RED_JPX, "base64"),
    ),
  );
  const firstPage = objects.length + 1;
  const [width, height] = size;
  for (let page = 1; page <= pageCount; page++) {
    const isFirst = page === 1;
    const draw = isFirst && image ? "q 200 0 0 200 50 100 cm /Im Do Q" : "";
    const annotations =
      isFirst && linkTo
        ? `/Annots [<< /Type /Annot /Subtype /Link /Rect [50 ${height - 200} 300 ${height - 150}] /Border [0 0 0] ` +
          `/Dest [${firstPage + 2 * (linkTo - 1)} 0 R /XYZ 0 ${height} 0] >>]`
        : "";
    const number = objects.length + 1;
    add(
      `<< /Type /Page /Parent 2 0 R /MediaBox [0 0 ${width} ${height}] ${annotations} ` +
        `/Resources << /Font << /F 3 0 R >> /XObject << /Im 4 0 R >> >> /Contents ${number + 1} 0 R >>`,
    );
    add(stream("", Buffer.from(`BT /F 24 Tf 50 ${height - 80} Td (This is page ${page}) Tj ET ${draw}`)));
  }
  const kids = Array.from({ length: pageCount }, (_, i) => `${firstPage + 2 * i} 0 R`).join(" ");
  objects[1] = Buffer.from(`<< /Type /Pages /Count ${pageCount} /Kids [${kids}] >>`);

  const parts = [Buffer.from("%PDF-1.7\n")];
  let length = parts[0]!.length;
  const offsets = objects.map((object, index) => {
    const offset = length;
    const part = Buffer.concat([Buffer.from(`${index + 1} 0 obj\n`), object, Buffer.from("\nendobj\n")]);
    parts.push(part);
    length += part.length;
    return offset;
  });
  const entries = offsets.map((offset) => `${String(offset).padStart(10, "0")} 00000 n \n`).join("");
  parts.push(
    Buffer.from(
      `xref\n0 ${objects.length + 1}\n0000000000 65535 f \n${entries}` +
        `trailer\n<< /Size ${objects.length + 1} /Root 1 0 R >>\nstartxref\n${length}\n%%EOF\n`,
    ),
  );
  return Buffer.concat(parts).toString("base64");
}
