import Feature from "ol/Feature";
import OpenLayersMap from "ol/Map";
import View from "ol/View";
import Zoom from "ol/control/Zoom";
import Point from "ol/geom/Point";
import { defaults as defaultInteractions } from "ol/interaction/defaults";
import VectorLayer from "ol/layer/Vector";
import { fromLonLat } from "ol/proj";
import VectorSource from "ol/source/Vector";
import CircleStyle from "ol/style/Circle";
import Fill from "ol/style/Fill";
import Stroke from "ol/style/Stroke";
import Style from "ol/style/Style";
import { basemap, readTheme } from "./basemap";

// A location as the page lists it: an element with its WGS 84 coordinates.
function readLocations(section: Element): Feature<Point>[] {
  return [...section.querySelectorAll<HTMLElement>("[data-latitude][data-longitude]")].map(
    (element) => new Feature({
      geometry: new Point(fromLonLat([Number(element.dataset.longitude), Number(element.dataset.latitude)])),
    }),
  );
}

/** drawMap draws the locations listed in the element's section onto it. */
export function drawMap(element: HTMLElement): void {
  const section = element.closest("section");
  const { tiles, maxZoom, closest } = element.dataset;
  if (!section || !tiles) return;
  const locations = readLocations(section);
  if (locations.length === 0) return;

  const theme = readTheme(element);
  const source = new VectorSource({ features: locations });
  const marker = new Style({
    image: new CircleStyle({
      radius: 7,
      fill: new Fill({ color: theme.marker }),
      stroke: new Stroke({ color: theme.markerText, width: 2 }),
    }),
  });
  const map = new OpenLayersMap({
    target: element,
    layers: [basemap(tiles, Number(maxZoom), theme), new VectorLayer({ source, style: marker })],
    // The page names its sources itself: OpenLayers' attribution writes
    // HTML strings, which the page's Trusted Types do not allow.
    controls: [new Zoom()],
    // The map moves only once it has the focus, so that it does not catch
    // a reader who scrolls past it.
    interactions: defaultInteractions({ onFocusOnly: true, altShiftDragRotate: false, pinchRotate: false }),
    view: new View({ maxZoom: 19, enableRotation: false }),
  });
  map.getView().fit(source.getExtent()!, { padding: [40, 40, 40, 40], maxZoom: Number(closest) });
}
