import { crc32, deflateSync } from "node:zlib";

// A vector tile of the sea with one town in its middle, encoded by hand: see
// https://github.com/mapbox/vector-tile-spec/tree/master/2.1.
const varint = (n: number): number[] => (n < 128 ? [n] : [(n % 128) + 128, ...varint(Math.floor(n / 128))]);
const int = (field: number, value: number) => [...varint(field * 8), ...varint(value)];
const bytes = (field: number, value: Iterable<number>) => {
  const data = [...value];
  return [...varint(field * 8 + 2), ...varint(data.length), ...data];
};
const text = (field: number, value: string) => bytes(field, Buffer.from(value));

const extent = 4096;
// One MoveTo to the middle, in zigzag encoding.
const point = [9, ...varint(extent), ...varint(extent)];
const town = [...bytes(2, [0, 0, 1, 1]), ...int(3, 1), ...bytes(4, point)];
const placeLabels = [
  ...int(15, 2),
  ...text(1, "place_labels"),
  ...bytes(2, town),
  ...text(3, "kind"),
  ...text(3, "name"),
  ...bytes(4, text(1, "town")),
  ...bytes(4, text(1, "Ibaraki")),
  ...int(5, extent),
];

// The whole tile: a MoveTo its corner, three LineTos and a ClosePath.
const square = [9, 0, 0, 26, ...varint(2 * extent), 0, 0, ...varint(2 * extent), ...varint(2 * extent - 1), 0, 15];
const ocean = [
  ...int(15, 2),
  ...text(1, "ocean"),
  ...bytes(2, [...int(3, 3), ...bytes(4, square)]),
  ...int(5, extent),
];

export const tile = Buffer.from([...bytes(3, ocean), ...bytes(3, placeLabels)]);

/** imageTile is a tile that is a PNG image of one colour. */
export function imageTile(color: number[], size = 256): Buffer {
  const uint32 = (value: number) => {
    const data = Buffer.alloc(4);
    data.writeUInt32BE(value);
    return data;
  };
  const chunk = (type: string, data: Buffer) => {
    const body = Buffer.concat([Buffer.from(type), data]);
    return Buffer.concat([uint32(data.length), body, uint32(crc32(body))]);
  };
  // Eight bits for each of red, green and blue; every row starts with its
  // filter, none.
  const header = Buffer.concat([uint32(size), uint32(size), Buffer.from([8, 2, 0, 0, 0])]);
  const row = [0, ...Array.from({ length: size }, () => color).flat()];
  const rows = Buffer.from(Array.from({ length: size }, () => row).flat());
  return Buffer.concat([
    Buffer.from("\x89PNG\r\n\x1a\n", "latin1"),
    chunk("IHDR", header),
    chunk("IDAT", deflateSync(rows)),
    chunk("IEND", Buffer.alloc(0)),
  ]);
}
