// A vector tile with one town in its middle, encoded by hand: see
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

export const tile = Buffer.from(bytes(3, placeLabels));
