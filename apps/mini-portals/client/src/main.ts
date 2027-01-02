// Draws the maps of a page. The page lists its locations in HTML, which is
// all a browser without scripts shows; each .map element draws those of its
// section, once it comes near the screen, so that a reader who never gets
// there asks nothing of the tile server.
import { drawMap } from "./map";

const observer = new IntersectionObserver(
  (entries) => {
    for (const entry of entries) {
      if (!entry.isIntersecting) continue;
      observer.unobserve(entry.target);
      drawMap(entry.target as HTMLElement);
    }
  },
  { rootMargin: "200px" },
);
for (const element of document.querySelectorAll<HTMLElement>(".map")) observer.observe(element);
