// Shows a PDF with PDF.js and keeps the reader's place in it. The place is a
// page and how far down it is, saved as one number: PAGE_LENGTH for each page
// before it, and a part of that for the page itself. READER.md describes when it
// moves.

import * as pdfjs from "/pdfjs/pdf.min.mjs";
import { EventBus, PDFLinkService, PDFViewer } from "/pdfjs/pdf_viewer.mjs";
import { placeSaver } from "/placesaver.js";

/** The length of a page, as in domain.PdfPageLength. */
const PAGE_LENGTH = 1000;
/**
 * How long the pages have to stay where they are to become the place. This is
 * short, so that the place is saved before the reader goes back to the list.
 */
const DWELL_MS = 500;
/** Reading height, as a part of the height of the screen. */
const READING_HEIGHT = 0.25;
/** Stops to read where a link has led, far away, before the place moves there. */
const STOPS_TO_MOVE_FAR = 3;
/** More screens than this away from the place is far. */
const FAR_SCREENS = 3;
/** Scrolling less than this, in pixels, is not reading on. */
const MIN_SCROLL = 48;
/** Phones have little memory for drawing, and show nothing when it runs out. */
const MAX_CANVAS_PIXELS_ON_PHONES = 5 * 1024 * 1024;

const WORKER_URL = "/pdfjs/pdf.worker.min.mjs";

const scroller = document.querySelector(".pdfscroller");
const pages = scroller.querySelector(".pdfViewer");
const progress = document.querySelector(".progress");
const returnButton = document.querySelector(".returntoplace");
const article = scroller.dataset.article;

/** The position that is saved as the place. */
let place = Number(scroller.dataset.position);
/** The position on the screen. */
let current = place;
/** Where the page scrolled to by itself, until the user scrolls. */
let restingTop = null;
let ready = false;
let farAway = false;
/** Whether a link has led away from the place. */
let followedLink = false;
let stopsFarAway = 0;
/** The place before the reader scrolled far away from it. */
let previousPlace = null;
let dwellTimer = null;

// Before that of placeSaver, so that it saves the last place too.
document.addEventListener("visibilitychange", () => {
  if (document.visibilityState === "hidden") settle();
});

const savePosition = placeSaver(article, place, (position) => {
  place = position;
  previousPlace = null;
  if (ready) goTo(place);
  else current = place;
});

function startWorker() {
  const policy = window.trustedTypes?.createPolicy("pdf-worker", { createScriptURL: () => WORKER_URL });
  return new Worker(policy ? policy.createScriptURL("") : WORKER_URL, { type: "module" });
}

class LinkService extends PDFLinkService {
  goToDestination(destination) {
    followedLink = true;
    return super.goToDestination(destination);
  }
}

const eventBus = new EventBus();
// A link leads to a place, and does not change the size of the pages.
const linkService = new LinkService({ eventBus, ignoreDestinationZoom: true });
const viewer = new PDFViewer({
  container: scroller,
  viewer: pages,
  eventBus,
  linkService,
  annotationMode: pdfjs.AnnotationMode.ENABLE, // forms cannot be filled in
  imageResourcesPath: "/pdfjs/images/",
  // The text is small enough on a phone without space next to the pages.
  removePageBorders: matchMedia("(width < 48rem)").matches,
  maxCanvasPixels: matchMedia("(pointer: coarse)").matches ? MAX_CANVAS_PIXELS_ON_PHONES : undefined,
});
linkService.setViewer(viewer);

function maxScroll() {
  return scroller.scrollHeight - scroller.clientHeight;
}

/** Where a page is, in pixels from the start of what scrolls. */
function pageBox(index) {
  const { top, height } = pages.children[index].getBoundingClientRect();
  return { top: top - scroller.getBoundingClientRect().top + scroller.scrollTop, height };
}

/**
 * Pairs of how far the pages are scrolled, and what is at reading height then.
 * In between, both grow evenly. Reading height is at the top of the screen at
 * the start and at its bottom at the end, so that every position can be reached.
 */
function readingLine() {
  const screen = scroller.clientHeight;
  const line = screen * READING_HEIGHT;
  const end = maxScroll();
  const points = [[0, 0], [end, scroller.scrollHeight]];
  if (end > screen) points.splice(1, 0, [line, 2 * line], [end - (screen - line), end - screen + 2 * line]);
  return points;
}

/** Finds the value for x on the line through the points. */
function interpolate(points, x) {
  const next = Math.max(1, points.findIndex(([px]) => px >= x));
  const [x0, y0] = points[next - 1];
  const [x1, y1] = points[next];
  return y0 + ((x - x0) / (x1 - x0)) * (y1 - y0);
}

/** The position at reading height. */
function positionOnScreen() {
  if (maxScroll() <= 0) return 0;
  const y = interpolate(readingLine(), Math.min(scroller.scrollTop, maxScroll()));
  let first = 0;
  let last = pages.children.length - 1;
  while (first < last) {
    const middle = Math.ceil((first + last) / 2);
    if (pageBox(middle).top <= y) first = middle;
    else last = middle - 1;
  }
  const { top, height } = pageBox(first);
  const part = Math.min(1, Math.max(0, (y - top) / height));
  // Only the end of the last page is the end. Others are not the next page yet.
  const isLast = first === pages.children.length - 1;
  return first * PAGE_LENGTH + Math.min(Math.floor(part * PAGE_LENGTH), isLast ? PAGE_LENGTH : PAGE_LENGTH - 1);
}

/** Where to scroll to for a position: the reverse of positionOnScreen. */
function scrollTopFor(position) {
  if (position <= 0 || maxScroll() <= 0) return 0;
  const index = Math.min(Math.floor(position / PAGE_LENGTH), pages.children.length - 1);
  const { top, height } = pageBox(index);
  const y = top + (height * (position - index * PAGE_LENGTH)) / PAGE_LENGTH;
  return interpolate(readingLine().map(([scrolled, line]) => [line, scrolled]), y);
}

function pageOf(position) {
  return Math.min(Math.floor(position / PAGE_LENGTH) + 1, viewer.pagesCount);
}

function showProgress() {
  progress.textContent = `${pageOf(current)} / ${viewer.pagesCount}`;
  returnButton.hidden = previousPlace === null && !(farAway && followedLink);
  returnButton.textContent = `Back to page ${pageOf(previousPlace ?? place)}`;
}

function isFarAway() {
  return Math.abs(scroller.scrollTop - scrollTopFor(place)) > FAR_SCREENS * scroller.clientHeight;
}

/** Scrolls to a position, which is not reading on. */
function goTo(position) {
  stopDwelling();
  current = position;
  scroller.scrollTo({ top: scrollTopFor(position), behavior: "instant" });
  restingTop = scroller.scrollTop;
  farAway = isFarAway();
  if (!farAway) followedLink = false;
  stopsFarAway = 0;
  showProgress();
}

function stopDwelling() {
  clearTimeout(dwellTimer);
  dwellTimer = null;
}

function startDwelling() {
  stopDwelling();
  dwellTimer = setTimeout(onDwell, DWELL_MS);
}

/** Does not wait any longer for the place to follow. */
function settle() {
  if (dwellTimer !== null) onDwell();
}

function onDwell() {
  stopDwelling();
  if (!farAway) followedLink = false;
  if (current === place) return;
  // Looking back at something: the place is still on the screen, further down.
  if (current < place && scrollTopFor(place) - scroller.scrollTop < scroller.clientHeight / 2) return;
  if (farAway && followedLink && ++stopsFarAway < STOPS_TO_MOVE_FAR) return;
  setPlace(current, farAway ? place : null);
}

function setPlace(position, previous) {
  place = position;
  previousPlace = previous;
  farAway = false;
  followedLink = false;
  stopsFarAway = 0;
  showProgress();
  savePosition(place, { now: true });
}

function onReturn() {
  if (previousPlace !== null) setPlace(previousPlace, null);
  goTo(place);
}

function onScroll() {
  if (!ready) return;
  if (restingTop !== null) {
    if (Math.abs(scroller.scrollTop - restingTop) < MIN_SCROLL) return;
    restingTop = null;
  }
  current = positionOnScreen();
  farAway = isFarAway();
  if (!farAway) stopsFarAway = 0;
  showProgress();
  startDwelling();
}

/** Changes the size of the pages, and stays where the reader is. */
function resize(change) {
  if (!ready) return;
  const position = current;
  change();
  goTo(position);
  if (current !== place) startDwelling();
}

function fitPages() {
  viewer.currentScaleValue = "auto";
}

function savePages(count) {
  // The reading list can do without. The next time the PDF is opened tries again.
  fetch(`/articles/${article}/pages`, {
    method: "POST",
    body: new URLSearchParams({ pages: count }),
    redirect: "manual",
  }).catch(() => {});
}

eventBus.on("pagesinit", () => {
  fitPages();
  ready = true;
  goTo(place);
});
// Until now, all pages were taken to be as large as the first one.
eventBus.on("pagesloaded", () => {
  if (restingTop !== null) goTo(current);
});

// The page opens at the place, not where it was scrolled to.
history.scrollRestoration = "manual";
scroller.addEventListener("scroll", onScroll, { passive: true });
returnButton.addEventListener("click", onReturn);
pages.addEventListener("click", settle);
// Before the click on a link there loads the reading list, which shows the place.
document.querySelector(".readerbar").addEventListener("pointerdown", settle);
document.querySelector(".zoomin").addEventListener("click", () => resize(() => viewer.increaseScale()));
document.querySelector(".zoomout").addEventListener("click", () => resize(() => viewer.decreaseScale()));
addEventListener("resize", () =>
  resize(() => {
    if (viewer.currentScaleValue === "auto") fitPages();
  }),
);
// So that the keys that scroll work at once.
scroller.focus({ preventScroll: true });

try {
  pdfjs.GlobalWorkerOptions.workerPort = startWorker();
  const pdf = await pdfjs.getDocument({
    url: `/articles/${article}/pdf`,
    cMapUrl: "/pdfjs/cmaps/",
    iccUrl: "/pdfjs/iccs/",
    standardFontDataUrl: "/pdfjs/standard_fonts/",
    wasmUrl: "/pdfjs/wasm/",
  }).promise;
  if (pdf.numPages !== Number(scroller.dataset.pages)) savePages(pdf.numPages);
  linkService.setDocument(pdf);
  viewer.setDocument(pdf);
  await viewer.firstPagePromise;
} catch (error) {
  console.error("The PDF cannot be shown", error);
  scroller.querySelector(".pdfproblem").hidden = false;
}
