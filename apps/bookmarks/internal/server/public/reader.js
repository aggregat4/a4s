// Keeps the reader's place in an article. The place is a paragraph, and is
// saved as the offset of its start in the text without markup. READER.md
// describes when it moves.

/** How long a paragraph has to stay at reading height to become the place. */
const DWELL_MS = 1500;
/** Reading height, as a part of the height of the screen. */
const READING_HEIGHT = 0.25;
/** Paragraphs to read far away from the place before it moves there. */
const PARAGRAPHS_TO_MOVE_FAR = 3;
/** Scrolling less than this, in pixels, is not reading on. */
const MIN_SCROLL = 48;
/** A request without an answer must not keep later places from being saved. */
const SAVE_TIMEOUT_MS = 10_000;

const BLOCKS =
  "p, div, section, article, aside, li, dt, dd, pre, blockquote, figure, figcaption, summary, details, tr, caption, h1, h2, h3, h4, h5, h6";

const body = document.querySelector(".articlebody");
const text = body.querySelector(".articletext");
const marker = body.querySelector(".place");
const percent = document.querySelector(".percent");
const wordsLeft = document.querySelector(".wordsleft");
const saveStatus = document.querySelector(".savestatus");
const returnButton = document.querySelector(".returntoplace");
const positionUrl = `/articles/${body.dataset.article}/position`;

/**
 * Finds the paragraphs: text in the same block, up to an empty line made of two
 * line breaks.
 * @returns {{ start: number, range: Range }[]}
 */
function findParagraphs() {
  const paragraphs = [];
  let offset = 0;
  let block = null;
  let lineBreaks = 0;
  const walker = document.createTreeWalker(text, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT);
  while (walker.nextNode()) {
    const node = walker.currentNode;
    if (node.nodeType === Node.ELEMENT_NODE) {
      if (node.localName === "br") lineBreaks++;
      continue;
    }
    const start = node.data.search(/\S/);
    if (start >= 0) {
      const nearest = node.parentElement.closest(BLOCKS);
      if (nearest !== block || lineBreaks > 1) {
        const range = new Range();
        range.setStart(node, start);
        // Nobody has started reading at the first paragraph.
        paragraphs.push({ start: paragraphs.length ? offset + start : 0, range });
        block = nearest;
      }
      paragraphs.at(-1).range.setEnd(node, node.data.trimEnd().length);
      lineBreaks = 0;
    }
    offset += node.length;
  }
  return paragraphs;
}

const paragraphs = findParagraphs();

/** The paragraph that is the place. */
let place = paragraphAt(Number(body.dataset.position));
/** The position that the server has. */
let savedPosition = Number(body.dataset.position);
let unsaved = false;
let saving = false;
let saveTimer;
/** Where the place was on the screen when it was set, until the user scrolls. */
let restingTop = null;
/** The paragraph at reading height, and the timer that makes it the place. */
let current = null;
let dwellTimer;
/** Paragraphs that were read far away from the place. */
let readFarAway = 0;
let farAway = false;
/** The place before a tap far away from it, which may have been a mistake. */
let previousPlace = null;
/** Whether text was selected when the finger or mouse button went down. */
let hadSelection = false;

function paragraphAt(position) {
  return Math.max(0, paragraphs.findLastIndex((paragraph) => paragraph.start <= position));
}

function rectOf(index) {
  return paragraphs[index].range.getBoundingClientRect();
}

/**
 * The height of the screen. Unlike innerHeight, it does not change when a phone
 * hides its address bar or the user zooms in.
 */
function screenHeight() {
  return document.documentElement.clientHeight;
}

/** The last paragraph that starts above y, a height on the screen. */
function paragraphAbove(y) {
  let found = 0;
  for (let index = 0; index < paragraphs.length; index++) {
    const { top, height } = rectOf(index);
    if (height === 0) continue; // in a closed <details>
    if (top > y) break;
    found = index;
  }
  return found;
}

/**
 * Reading height in pixels. It moves down to the bottom of the screen at the end
 * of the page, where the last paragraphs cannot scroll any higher.
 */
function readingLine() {
  const scrollable = document.documentElement.scrollHeight - screenHeight();
  const tail = Math.min(screenHeight() * (1 - READING_HEIGHT), scrollable);
  const remaining = Math.max(0, scrollable - scrollY);
  const line = screenHeight() * READING_HEIGHT;
  if (tail <= 0 || remaining >= tail) return line;
  return line + (screenHeight() - line) * (1 - remaining / tail);
}

function isFarAway() {
  const { top, bottom } = rectOf(place);
  return bottom < -2 * screenHeight() || top > 3 * screenHeight();
}

function showPlace() {
  const rect = rectOf(place);
  marker.hidden = rect.height === 0;
  marker.style.setProperty("--place-top", `${rect.top - body.getBoundingClientRect().top}px`);
  marker.style.setProperty("--place-height", `${rect.height}px`);
  const length = Number(body.dataset.length) || text.textContent.length;
  const words = Number(body.dataset.words);
  const part = Math.min(1, paragraphs[place].start / length);
  percent.textContent = `${Math.floor(100 * part)}%`;
  if (words > 0) {
    // As in the reading list, words are taken to be spread evenly.
    wordsLeft.textContent = ` · ${(words - Math.floor(words * part)).toLocaleString("en")} words left`;
  }
}

function showReturnButton() {
  returnButton.hidden = !farAway && previousPlace === null;
  returnButton.textContent = previousPlace === null ? "Back to my place" : "Undo";
}

function restHere() {
  clearTimeout(dwellTimer);
  current = null;
  readFarAway = 0;
  farAway = isFarAway();
  showReturnButton();
  restingTop = rectOf(place).top;
}

function scrollToPlace() {
  scrollBy({ top: rectOf(place).top - screenHeight() * READING_HEIGHT, behavior: "instant" });
  restHere();
}

function setPlace(index) {
  place = index;
  readFarAway = 0;
  farAway = false;
  previousPlace = null;
  showReturnButton();
  showPlace();
  unsaved = true;
  // Holding down a key moves through many paragraphs.
  clearTimeout(saveTimer);
  saveTimer = setTimeout(save, 300);
}

function send(position) {
  return fetch(positionUrl, {
    method: "POST",
    body: new URLSearchParams({ position }),
    keepalive: true, // the page may be closing
    redirect: "manual", // to the sign-in page, when the session has ended
    signal: AbortSignal.timeout(SAVE_TIMEOUT_MS),
  });
}

/**
 * Saves the place, and again if it has changed in the meantime. There is only
 * one request at a time: one that is overtaken would bring an older place back.
 */
async function save() {
  clearTimeout(saveTimer);
  if (saving) return;
  saving = true;
  try {
    while (unsaved) {
      const position = paragraphs[place].start;
      const response = await send(position);
      if (!response.ok) throw new Error(`the server answered ${response.status}`);
      savedPosition = position;
      unsaved = position !== paragraphs[place].start;
    }
    saveStatus.textContent = "";
  } catch {
    saveStatus.textContent = "Place not saved";
  } finally {
    saving = false;
  }
}

/** Saves the place of a page that may be closing, which cannot wait. */
function saveNow() {
  if (saving) send(paragraphs[place].start).catch(() => {}); // save() reports it
  else save();
}

/** Goes to the place that another device has saved in the meantime. */
async function refresh() {
  if (unsaved) {
    await save();
    return;
  }
  try {
    const response = await fetch(positionUrl, { redirect: "manual" });
    if (!response.ok) return;
    const { position } = await response.json();
    if (unsaved || position === savedPosition) return;
    savedPosition = position;
    place = paragraphAt(position);
    previousPlace = null;
    showPlace();
    scrollToPlace();
  } catch {
    // Offline. The next place that cannot be saved is reported.
  }
}

function onDwell() {
  if (current === place) {
    readFarAway = 0;
    return;
  }
  // Looking back at something: the place is still on the screen, further down.
  const { top } = rectOf(place);
  if (current < place && top >= 0 && top < screenHeight()) return;
  if (farAway && ++readFarAway < PARAGRAPHS_TO_MOVE_FAR) return;
  setPlace(current);
}

function onScroll() {
  if (restingTop !== null) {
    if (Math.abs(rectOf(place).top - restingTop) < MIN_SCROLL) return;
    restingTop = null;
  }
  farAway = isFarAway();
  showReturnButton();
  const next = paragraphAbove(readingLine());
  if (next === current) return;
  current = next;
  clearTimeout(dwellTimer);
  dwellTimer = setTimeout(onDwell, DWELL_MS);
}

function onClick(event) {
  // This click may have ended the selection.
  if (event.target.closest("a, summary") || hadSelection || !getSelection().isCollapsed) return;
  const before = farAway ? place : null;
  setPlace(paragraphAbove(event.clientY));
  previousPlace = before;
  restHere();
}

function onReturn() {
  if (previousPlace !== null) setPlace(previousPlace);
  scrollToPlace();
}

function onKeydown(event) {
  if (event.ctrlKey || event.metaKey || event.altKey) return;
  const step = { j: 1, k: -1 }[event.key];
  const next = place + step;
  if (!step || !paragraphs[next]) return;
  setPlace(next);
  scrollToPlace();
}

if (paragraphs.length > 0) {
  // The page opens at the place, not where it was scrolled to.
  history.scrollRestoration = "manual";
  showPlace();
  if (place > 0 && !location.hash) scrollToPlace();
  else restHere();

  new ResizeObserver(showPlace).observe(body);
  // Turning a phone or tablet changes where everything is. The height alone
  // also changes when the browser hides its address bar.
  let width = document.documentElement.clientWidth;
  addEventListener("resize", () => {
    if (document.documentElement.clientWidth === width) return;
    width = document.documentElement.clientWidth;
    if (!farAway) scrollToPlace();
  });
  addEventListener("load", () => {
    // Images of an unknown size have moved the text.
    if (restingTop !== null && place > 0 && !location.hash) scrollToPlace();
  });

  addEventListener("scroll", onScroll, { passive: true });
  text.addEventListener("pointerdown", () => {
    hadSelection = !getSelection().isCollapsed;
  });
  text.addEventListener("click", onClick);
  document.addEventListener("keydown", onKeydown);
  returnButton.addEventListener("click", onReturn);
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "visible") refresh();
    else if (unsaved) saveNow();
  });
  addEventListener("pageshow", (event) => {
    if (event.persisted) refresh();
  });
  addEventListener("online", () => {
    if (unsaved) save();
  });
}
