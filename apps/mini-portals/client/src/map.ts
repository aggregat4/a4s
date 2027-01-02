import Feature from "ol/Feature";
import OpenLayersMap from "ol/Map";
import Overlay from "ol/Overlay";
import View from "ol/View";
import Zoom from "ol/control/Zoom";
import { boundingExtent, getHeight, getWidth } from "ol/extent";
import type { FeatureLike } from "ol/Feature";
import Point from "ol/geom/Point";
import { defaults as defaultInteractions } from "ol/interaction/defaults";
import VectorLayer from "ol/layer/Vector";
import { fromLonLat, get as getProjection } from "ol/proj";
import Cluster from "ol/source/Cluster";
import VectorSource from "ol/source/Vector";
import CircleStyle from "ol/style/Circle";
import Fill from "ol/style/Fill";
import Stroke from "ol/style/Stroke";
import Style from "ol/style/Style";
import Text from "ol/style/Text";
import { basemap, imageBasemap, readTheme, type Theme } from "./basemap";

const padding = [40, 40, 40, 40];

// A location as the page lists it: an element with its WGS 84 coordinates.
function readLocations(section: Element): Feature<Point>[] {
  return [...section.querySelectorAll<HTMLElement>("[data-latitude][data-longitude]")].map(
    (item) => new Feature({
      geometry: new Point(fromLonLat([Number(item.dataset.longitude), Number(item.dataset.latitude)])),
      item,
    }),
  );
}

// A marker stands for one location, or for several too close to tell apart.
const locationsOf = (marker: FeatureLike) => marker.get("features") as Feature<Point>[];

function styleMarkers(theme: Theme): (marker: FeatureLike) => Style {
  const styles = new Map<number, Style>();
  return (marker) => {
    const count = locationsOf(marker).length;
    let style = styles.get(count);
    if (!style) {
      style = new Style({
        image: new CircleStyle({
          // Always drawn, and names on the map make way for it.
          declutterMode: "obstacle",
          radius: count === 1 ? 7 : 11 + Math.min(7, Math.log2(count)),
          fill: new Fill({ color: theme.marker }),
          stroke: new Stroke({ color: theme.markerText, width: 2 }),
        }),
        text: count === 1 ? undefined : new Text({
          text: String(count),
          declutterMode: "none",
          font: `12px ${theme.font}`,
          fill: new Fill({ color: theme.markerText }),
        }),
      });
      styles.set(count, style);
    }
    return style;
  };
}

// Draws a map of the source's locations onto an element.
function createMap(element: HTMLElement, source: VectorSource<Feature<Point>>) {
  const { tiles, images, maxZoom, closest } = element.dataset;
  const theme = readTheme(element);
  const markers = new VectorLayer({
    source: new Cluster({ source, distance: 30, minDistance: 20 }),
    style: styleMarkers(theme),
    declutter: true,
  });
  // The view ends at the world's north and south, but not at its east and
  // west: a map wider than high can then always show the whole world.
  const [, south, , north] = getProjection("EPSG:3857")!.getExtent();
  const view = new View({
    maxZoom: 19,
    enableRotation: false,
    extent: [-Infinity, south!, Infinity, north!],
    smoothExtentConstraint: false,
    smoothResolutionConstraint: false,
  });
  const map = new OpenLayersMap({
    target: element,
    layers: [
      images === undefined ? basemap(tiles!, Number(maxZoom), theme) : imageBasemap(tiles!, Number(maxZoom)),
      markers,
    ],
    // The page names its sources itself: OpenLayers' attribution writes
    // HTML strings, which the page's Trusted Types do not allow.
    controls: [new Zoom()],
    // The map moves only once it has the focus, so that it does not catch
    // a reader who scrolls past it.
    interactions: defaultInteractions({ onFocusOnly: true, altShiftDragRotate: false, pinchRotate: false }),
    view,
  });
  const showAll = () => view.fit(source.getExtent()!, { padding, maxZoom: Number(closest) });
  return { map, view, markers, showAll };
}

/** drawMap draws the locations listed in the element's section onto it: all
 *  of them or, where the list has buttons to show one, the one chosen. */
export function drawMap(element: HTMLElement): void {
  const section = element.closest("section");
  if (!section) return;
  const locations = readLocations(section);
  if (locations.length === 0) return;
  if (section.querySelector(showButton)) drawChosen(element, locations);
  else drawAll(element, locations);
}

const showButton = "button.map-show";

function drawChosen(element: HTMLElement, locations: Feature<Point>[]): void {
  const source = new VectorSource<Feature<Point>>();
  const { showAll } = createMap(element, source);
  const buttons = locations.map((location) => (location.get("item") as HTMLElement).querySelector(showButton)!);
  const show = (chosen: number) => {
    buttons.forEach((button, i) => button.setAttribute("aria-pressed", String(i === chosen)));
    source.clear();
    source.addFeature(locations[chosen]!);
    showAll();
  };
  buttons.forEach((button, i) => button.addEventListener("click", () => show(i)));
  show(0);
}

function drawAll(element: HTMLElement, locations: Feature<Point>[]): void {
  const { map, view, markers, showAll } = createMap(element, new VectorSource({ features: locations }));
  showAll();
  const list = document.createElement("ul");
  const box = document.createElement("div");
  box.className = "map-popup";
  box.append(list);
  const popup = new Overlay({ element: box, positioning: "bottom-center", offset: [0, -14], autoPan: { margin: 10 } });
  map.addOverlay(popup);

  const markerAt = (pixel: number[]) =>
    map.forEachFeatureAtPixel(pixel, (marker) => marker, { layerFilter: (layer) => layer === markers, hitTolerance: 5 });
  const duration = matchMedia("(prefers-reduced-motion: reduce)").matches ? 0 : 300;

  // Not "click", which a double click fires too: its zoom would cut ours
  // short.
  map.on("singleclick", (event) => {
    popup.setPosition(undefined);
    const marker = markerAt(event.pixel);
    if (!marker) return;
    const chosen = locationsOf(marker);
    const extent = boundingExtent(chosen.map((location) => location.getGeometry()!.getCoordinates()));
    // Zoom in on several, unless they are in one place or the map is as
    // close as it gets.
    if (Math.max(getWidth(extent), getHeight(extent)) > 1 && view.getZoom()! < view.getMaxZoom()) {
      view.fit(extent, { padding, duration });
      return;
    }
    list.replaceChildren(...chosen.map((location) => {
      const item = document.createElement("li");
      item.append(...[...(location.get("item") as HTMLElement).cloneNode(true).childNodes]);
      return item;
    }));
    popup.setPosition((marker.getGeometry() as Point).getCoordinates());
  });
  map.on("pointermove", (event) => {
    if (!event.dragging) element.classList.toggle("map-on-marker", markerAt(event.pixel) !== undefined);
  });
  element.addEventListener("keydown", (event) => {
    if (event.key === "Escape") popup.setPosition(undefined);
  });
}
