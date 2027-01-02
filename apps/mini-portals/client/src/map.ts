import Feature from "ol/Feature";
import OpenLayersMap from "ol/Map";
import type { Coordinate } from "ol/coordinate";
import Overlay from "ol/Overlay";
import View from "ol/View";
import Zoom from "ol/control/Zoom";
import { boundingExtent, containsCoordinate, getHeight, getWidth } from "ol/extent";
import type { FeatureLike } from "ol/Feature";
import Point from "ol/geom/Point";
import { defaults as defaultInteractions } from "ol/interaction/defaults";
import VectorLayer from "ol/layer/Vector";
import { fromLonLat, get as getProjection, toLonLat } from "ol/proj";
import Cluster from "ol/source/Cluster";
import VectorSource from "ol/source/Vector";
import { getDistance } from "ol/sphere";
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
 *  of them or, where the list has buttons to show one, the one chosen. In a
 *  form, it draws those its field lists. */
export function drawMap(element: HTMLElement): void {
  const field = element.closest("form")?.querySelector<HTMLTextAreaElement>("textarea[name=locations]");
  if (field) {
    drawField(element, field);
    return;
  }
  const section = element.closest("section");
  if (!section) return;
  const locations = readLocations(section);
  if (locations.length === 0) return;
  if (section.querySelector(showButton)) drawChosen(element, locations);
  else drawAll(element, locations);
}

/** choosePlaces lets a curator choose a spot on the map, for the button
 *  pressed before; other clicks only give the map the focus. */
function choosePlaces(element: HTMLElement, map: OpenLayersMap) {
  const hint = element.parentElement!.querySelector(".map-hint")!;
  let current: { button: HTMLButtonElement; place: (coordinates: string) => void } | undefined;

  const cancel = () => {
    current?.button.setAttribute("aria-pressed", "false");
    current = undefined;
    element.classList.remove("map-placing");
    hint.textContent = "";
  };
  /** Waits for a spot, and passes its latitude and longitude on. Pressing
   *  the button again cancels. */
  const choose = (button: HTMLButtonElement, place: (coordinates: string) => void) => {
    const again = current?.button === button;
    cancel();
    if (again) return;
    current = { button, place };
    button.setAttribute("aria-pressed", "true");
    element.classList.add("map-placing");
    hint.textContent = "Choose the right spot. Enter takes the middle, Escape cancels.";
    element.focus();
  };
  const chosen = (coordinate: Coordinate) => {
    if (!current) return;
    const { place } = current;
    cancel();
    // To some ten centimetres, as the server keeps them.
    const [longitude, latitude] = toLonLat(coordinate).map((degrees) => Number(degrees.toFixed(6)));
    place(`${latitude}, ${longitude}`);
  };
  // Not "click": a double click zooms in.
  map.on("singleclick", (event) => chosen(event.coordinate));
  element.addEventListener("keydown", (event) => {
    if (event.target !== element || !current) return;
    if (event.key === "Enter") chosen(map.getView().getCenter()!);
    if (event.key === "Escape") cancel();
  });
  return { choose, cancel };
}

// A place as the server finds it.
interface Place {
  name: string;
  address: string;
  latitude: number;
  longitude: number;
}

// Finds places by name, and shows them on the map or adds them.
function findPlaces(element: HTMLElement, map: OpenLayersMap, add: (coordinates: string) => void): void {
  const form = element.closest("form")!;
  const input = form.querySelector<HTMLInputElement>("input.place-name");
  // Not every portal has a search.
  if (!input) return;
  const status = form.querySelector(".place-status")!;
  const results = form.querySelector(".place-results")!;
  const ring = document.createElement("div");
  ring.className = "map-preview";
  const preview = new Overlay({ element: ring, positioning: "center-center", stopEvent: false });
  map.addOverlay(preview);
  let asking: AbortController | undefined;

  const failure = "The search did not work. Try again later.";
  const names = () => {
    if (input.value.trim()) return [input.value];
    const own = [
      form.querySelector<HTMLInputElement>("input[name=title]")!.value,
      ...form.querySelector<HTMLTextAreaElement>("textarea[name=aliases]")!.value.split("\n"),
    ];
    return own.filter((name) => name.trim());
  };
  const button = (text: string, { name, address }: Place, press: () => void) => {
    const made = document.createElement("button");
    made.type = "button";
    made.textContent = text;
    made.setAttribute("aria-label", `${text} ${name || address}`);
    made.addEventListener("click", press);
    return made;
  };
  const list = (place: Place) => {
    const center = fromLonLat([place.longitude, place.latitude]);
    const show = () => {
      map.getView().setCenter(center);
      map.getView().setZoom(Number(element.dataset.closest));
    };
    const item = document.createElement("li");
    const address = document.createElement("p");
    address.textContent = place.address;
    const actions = document.createElement("div");
    actions.className = "actions";
    actions.append(
      button("Show", place, () => {
        show();
        preview.setPosition(center);
      }),
      button("Add", place, () => {
        preview.setPosition(undefined);
        add(`${Number(place.latitude.toFixed(6))}, ${Number(place.longitude.toFixed(6))}`);
        show();
        status.textContent = `Added ${place.name || place.address}.`;
      }),
    );
    item.append(address, actions);
    return item;
  };
  // What has not been asked yet when the curator leaves never is.
  addEventListener("pagehide", () => asking?.abort());
  const find = async () => {
    asking?.abort();
    const { signal } = (asking = new AbortController());
    results.replaceChildren();
    preview.setPosition(undefined);
    const query = new URLSearchParams(names().map((name) => ["name", name]));
    if (!query.size) {
      status.textContent = "There is no name to look for.";
      return;
    }
    status.textContent = "Looking…";
    try {
      const response = await fetch(`/curate/places?${query}`, { signal });
      if (!response.ok) {
        // The server says what went wrong, unless it is not the portal's.
        const isMessage = response.headers.get("Content-Type")?.startsWith("text/plain");
        status.textContent = isMessage ? await response.text() : failure;
        return;
      }
      const places = (await response.json()) as Place[];
      status.textContent = places.length ? `Found ${places.length}:` : "Nothing found.";
      results.replaceChildren(...places.map(list));
    } catch {
      // Another search may have taken this one's place.
      if (!signal.aborted) status.textContent = failure;
    }
  };
  form.querySelector("button.place-find")!.addEventListener("click", () => void find());
  input.addEventListener("keydown", (event) => {
    // Enter would save the entry. It may also end a word being composed.
    if (event.key !== "Enter" || event.isComposing) return;
    event.preventDefault();
    void find();
  });
}

// A line of the locations' field, as the server reads it: latitude,
// longitude, and perhaps a label.
const linePattern = /^\s*([+-]?\d+(?:\.\d+)?)°?\s*,\s*([+-]?\d+(?:\.\d+)?)°?(?:[\s,]+(\S.*))?$/;

// Draws the locations that a form's field lists, one per line, and writes
// into it those that the curator adds or moves on the map.
function drawField(element: HTMLElement, field: HTMLTextAreaElement): void {
  const source = new VectorSource<Feature<Point>>();
  const { map, view, showAll } = createMap(element, source);
  const { choose, cancel } = choosePlaces(element, map);
  const add = element.closest("form")!.querySelector<HTMLButtonElement>("button.map-add")!;

  const readField = () => {
    cancel();
    source.clear();
    const moves: HTMLButtonElement[] = [];
    field.value.split("\n").forEach((line, i) => {
      const [, latitude, longitude, label] = linePattern.exec(line.trimEnd()) ?? [];
      // The server tells the curator about a line that is wrong.
      if (Math.abs(Number(latitude)) <= 90 && Math.abs(Number(longitude)) <= 180) {
        const point = fromLonLat([Number(longitude), Number(latitude)]);
        source.addFeature(new Feature(new Point(point)));
        const move = document.createElement("button");
        move.type = "button";
        move.className = "map-move";
        move.setAttribute("aria-pressed", "false");
        move.textContent = `Move ${label ?? `${latitude}, ${longitude}`}`;
        move.addEventListener("click", () => {
          if (!containsCoordinate(view.calculateExtent(), point)) view.setCenter(point);
          choose(move, (coordinates) => {
            const lines = field.value.split("\n");
            lines[i] = label ? `${coordinates} ${label}` : coordinates;
            write(lines.join("\n"));
          });
        });
        moves.push(move);
      }
    });
    add.parentElement!.replaceChildren(add, ...moves);
  };
  const write = (value: string) => {
    field.value = value;
    readField();
  };
  const append = (coordinates: string) => {
    const before = field.value.trimEnd();
    write(before ? `${before}\n${coordinates}` : coordinates);
  };
  const show = () => {
    if (source.isEmpty()) view.fit(getProjection("EPSG:3857")!.getExtent());
    else showAll();
  };

  add.addEventListener("click", () => choose(add, append));
  findPlaces(element, map, append);
  // While the curator types, the map follows; it goes there once they are
  // done.
  field.addEventListener("input", readField);
  field.addEventListener("change", show);
  readField();
  show();
}

const showButton = "button.map-show";

// A suggested location in the review's list.
interface Suggestion {
  feature: Feature<Point>;
  /** Where it was suggested. */
  suggested: Coordinate;
  show: HTMLButtonElement;
  move: HTMLButtonElement;
  undo: HTMLButtonElement;
  check: HTMLInputElement;
  /** The form's field for where it was moved to, empty when it was not. */
  corrected: HTMLInputElement;
  moved: HTMLOutputElement;
}

function readSuggestion(feature: Feature<Point>): Suggestion {
  const row = feature.get("item") as HTMLElement;
  return {
    feature,
    suggested: feature.getGeometry()!.getCoordinates(),
    show: row.querySelector(showButton)!,
    move: row.querySelector("button.map-move")!,
    undo: row.querySelector("button.map-undo")!,
    check: row.querySelector("input[type=checkbox]")!,
    corrected: row.querySelector("input[type=hidden]")!,
    moved: row.querySelector("output")!,
  };
}

// Draws the location chosen in the list, and moves it where the curator
// clicks after choosing to move it.
function drawChosen(element: HTMLElement, locations: Feature<Point>[]): void {
  const source = new VectorSource<Feature<Point>>();
  const { map, showAll } = createMap(element, source);
  const { choose, cancel } = choosePlaces(element, map);
  const suggestions = locations.map(readSuggestion);

  const show = (suggestion: Suggestion) => {
    cancel();
    for (const s of suggestions) s.show.setAttribute("aria-pressed", String(s === suggestion));
    source.clear();
    source.addFeature(suggestion.feature);
    showAll();
  };
  // Shows in the list where the form says the location was moved to.
  const readCorrected = ({ feature, suggested, undo, corrected, moved }: Suggestion) => {
    const isMoved = corrected.value !== "";
    const [latitude, longitude] = corrected.value.split(",").map(Number);
    const point = isMoved ? [longitude!, latitude!] : toLonLat(suggested);
    feature.getGeometry()!.setCoordinates(fromLonLat(point));
    const distance = Math.round(getDistance(toLonLat(suggested), point));
    moved.textContent = isMoved ? `Moved ${distance} m, to ${corrected.value}` : "";
    undo.hidden = !isMoved;
  };

  for (const suggestion of suggestions) {
    readCorrected(suggestion);
    suggestion.show.addEventListener("click", () => show(suggestion));
    suggestion.move.addEventListener("click", () => {
      // Stay where the curator has moved the map to, if it is the one shown.
      if (suggestion.show.getAttribute("aria-pressed") !== "true") show(suggestion);
      choose(suggestion.move, (coordinates) => {
        suggestion.corrected.value = coordinates;
        suggestion.check.checked = true;
        readCorrected(suggestion);
      });
    });
    suggestion.undo.addEventListener("click", () => {
      suggestion.corrected.value = "";
      readCorrected(suggestion);
      show(suggestion);
      // The button that had the focus is gone.
      suggestion.move.focus();
    });
  }
  show(suggestions[0]!);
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
