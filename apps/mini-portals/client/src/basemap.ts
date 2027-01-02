// The backgrounds. Readers see OpenStreetMap's data as vector tiles in the
// Shortbread schema (https://shortbread-tiles.org/schema/1.0/), drawn quietly
// in the portal's colours. Curators check locations on ready-made images,
// which name far more: the vector tiles lack the names of many buildings.
import type { FeatureLike } from "ol/Feature";
import MVT from "ol/format/MVT";
import TileLayer from "ol/layer/Tile";
import VectorTileLayer from "ol/layer/VectorTile";
import type RenderFeature from "ol/render/Feature";
import ImageTile from "ol/source/ImageTile";
import VectorTileSource from "ol/source/VectorTile";
import Fill from "ol/style/Fill";
import Stroke from "ol/style/Stroke";
import Style from "ol/style/Style";
import Text from "ol/style/Text";
import type Tile from "ol/Tile";
import TileState from "ol/TileState";
import type VectorTile from "ol/VectorTile";

/** The colours and the font a theme sets on the map. */
export interface Theme {
  land: string;
  water: string;
  green: string;
  building: string;
  road: string;
  border: string;
  label: string;
  marker: string;
  markerText: string;
  font: string;
}

export function readTheme(element: HTMLElement): Theme {
  const style = getComputedStyle(element);
  const color = (name: string) => style.getPropertyValue(`--portal-map-${name}`).trim();
  return {
    land: color("land"),
    water: color("water"),
    green: color("green"),
    building: color("building"),
    road: color("road"),
    border: color("border"),
    label: color("label"),
    marker: color("marker"),
    markerText: color("marker-text"),
    font: style.fontFamily,
  };
}

// Drawing order of the tiles' layers; a layer not listed is not read.
const layerOrder = [
  "ocean",
  "land",
  "sites",
  "water_polygons",
  "water_lines",
  "street_polygons",
  "pier_polygons",
  "buildings",
  "streets",
  "boundaries",
  "street_labels",
  "place_labels",
  "boundary_labels",
];

const greens = new Set([
  "forest", "grass", "grassland", "meadow", "park", "garden", "scrub", "heath", "orchard", "vineyard",
  "village_green", "recreation_ground", "golf_course", "cemetery",
]);

// A road's width in pixels at zoom 14, and the zoom it appears at.
const roads: Record<string, [width: number, from: number]> = {
  motorway: [4, 5],
  trunk: [3.5, 7],
  primary: [3, 9],
  secondary: [2.5, 10],
  tertiary: [2, 11],
  unclassified: [1.5, 13],
  residential: [1.5, 13],
  living_street: [1.5, 13],
  pedestrian: [1, 14],
  service: [0.8, 15],
  track: [0.5, 15],
  footway: [0.5, 15],
  path: [0.5, 15],
  steps: [0.5, 15],
  rail: [0.8, 11],
};

// A place's text size in pixels, and the zoom it appears at.
const places: Record<string, [size: number, from: number]> = {
  capital: [14, 4],
  state_capital: [13, 5],
  city: [13, 6],
  town: [12, 9],
  village: [11, 12],
  suburb: [11, 12],
  quarter: [10, 14],
  neighbourhood: [10, 14],
  hamlet: [10, 14],
  island: [11, 11],
};

const resolutionAtZoom0 = 156543.03392804097;

/** styleTiles returns the style function that draws the tiles in a theme. */
function styleTiles(theme: Theme): (feature: FeatureLike, resolution: number) => Style | undefined {
  // Tiles have thousands of features and few looks: each look is made once.
  const made = new Map<string, Style>();
  const once = (key: string, make: () => Style) => {
    let style = made.get(key);
    if (!style) {
      style = make();
      made.set(key, style);
    }
    return style;
  };
  const zIndex = (layer: string) => layerOrder.indexOf(layer);
  const fill = (layer: string, color: string) =>
    once(`fill ${layer} ${color}`, () => new Style({ zIndex: zIndex(layer), fill: new Fill({ color }) }));
  const line = (layer: string, color: string, width: number, lineDash?: number[]) =>
    once(`line ${layer} ${color} ${width}`, () => new Style({ zIndex: zIndex(layer), stroke: new Stroke({ color, width, lineDash }) }));
  const label = (layer: string, text: string, size: number, placement: "point" | "line" = "point") =>
    once(`label ${layer} ${size} ${text}`, () => new Style({
      zIndex: zIndex(layer),
      text: new Text({
        text,
        placement,
        font: `${size}px ${theme.font}`,
        fill: new Fill({ color: theme.label }),
        stroke: new Stroke({ color: theme.land, width: 3 }),
      }),
    }));

  return (feature, resolution) => {
    const zoom = Math.log2(resolutionAtZoom0 / resolution);
    const layer = feature.get("layer") as string;
    const kind = feature.get("kind") as string | undefined;
    // The portal's pages are in English.
    const name = (feature.get("name_en") || feature.get("name")) as string | undefined;
    switch (layer) {
      case "ocean":
      case "water_polygons":
        return fill(layer, theme.water);
      case "land":
      case "sites":
        return kind && greens.has(kind) ? fill(layer, theme.green) : undefined;
      case "water_lines":
        return line(layer, theme.water, kind === "river" || kind === "canal" ? 2 : 1);
      case "street_polygons":
      case "pier_polygons":
        return fill(layer, theme.road);
      case "buildings":
        return fill(layer, theme.building);
      case "streets": {
        const road = kind ? roads[kind] : undefined;
        if (!road || zoom < road[1] || feature.get("tunnel") === true) return undefined;
        // Widths grow with the map, in steps, so that looks are shared.
        const width = Math.max(0.5, Math.round(road[0] * 1.5 ** (Math.floor(zoom) - 14) * 2) / 2);
        return line(layer, kind === "rail" ? theme.border : theme.road, width);
      }
      case "boundaries": {
        const level = Number(feature.get("admin_level"));
        if (feature.get("maritime") === true || (level !== 2 && !(level === 4 && zoom >= 5))) return undefined;
        return line(layer, theme.border, level === 2 ? 1 : 0.5, level === 2 ? undefined : [4, 3]);
      }
      case "street_labels":
        return name && zoom >= 16 ? label(layer, name, 10, "line") : undefined;
      case "place_labels": {
        const place = kind ? places[kind] : undefined;
        return name && place && zoom >= place[1] ? label(layer, name, place[0]) : undefined;
      }
      case "boundary_labels":
        return name && Number(feature.get("admin_level")) === 2 && zoom < 7 ? label(layer, name, 12) : undefined;
    }
    return undefined;
  };
}

// The pages send no referrer to other sites; the tile server's policy asks
// for one, so a tile's request names the portal, without the page.
async function fetchTile(url: string, signal?: AbortSignal): Promise<Response> {
  const response = await fetch(url, { referrerPolicy: "origin", credentials: "omit", signal });
  if (!response.ok) throw new Error(`The tile server answered ${response.status}.`);
  return response;
}

function loadTile(tile: Tile, url: string): void {
  const vectorTile = tile as VectorTile<RenderFeature>;
  vectorTile.setLoader((extent, _resolution, projection) => {
    fetchTile(url)
      .then((response) => response.arrayBuffer())
      .then((data) => {
        vectorTile.setFeatures(vectorTile.getFormat().readFeatures(data, { extent, featureProjection: projection }) as RenderFeature[]);
      })
      // Without tiles, the markers stay on a plain background.
      .catch(() => vectorTile.setState(TileState.ERROR));
  });
}

/** basemap returns the background layer for tiles at url, which has
 *  {z}, {x} and {y} in it, up to maxZoom. */
export function basemap(url: string, maxZoom: number, theme: Theme): VectorTileLayer {
  return new VectorTileLayer({
    declutter: true,
    source: new VectorTileSource({
      format: new MVT({ layers: layerOrder }),
      url,
      maxZoom,
      tileLoadFunction: loadTile,
    }),
    style: styleTiles(theme),
  });
}

/** imageBasemap returns the background layer for tiles that are images. */
export function imageBasemap(url: string, maxZoom: number): TileLayer<ImageTile> {
  return new TileLayer({
    source: new ImageTile({
      maxZoom,
      loader: async (z, x, y, { signal }) => {
        const address = url.replace("{z}", String(z)).replace("{x}", String(x)).replace("{y}", String(y));
        return createImageBitmap(await (await fetchTile(address, signal)).blob());
      },
    }),
  });
}
