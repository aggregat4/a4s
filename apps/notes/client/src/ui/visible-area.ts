/**
 * Keeps an element as tall as what can be seen of the page. A phone's
 * keyboard covers the page's lower part, and may move the page up, without
 * making it smaller; only the visual viewport tells. The stylesheet uses
 * `--visible-top` and `--visible-height`.
 */
export function followVisibleArea(element: HTMLElement): () => void {
  const viewport = window.visualViewport;
  if (!viewport) return () => undefined;
  const clear = () => {
    element.style.removeProperty("--visible-top");
    element.style.removeProperty("--visible-height");
  };
  const update = () => {
    // Zoomed in, the visual viewport is a part of the page the user moves around.
    if (viewport.scale > 1.01) return clear();
    element.style.setProperty("--visible-top", `${viewport.offsetTop}px`);
    element.style.setProperty("--visible-height", `${viewport.height}px`);
  };
  viewport.addEventListener("resize", update);
  viewport.addEventListener("scroll", update);
  update();
  return () => {
    viewport.removeEventListener("resize", update);
    viewport.removeEventListener("scroll", update);
    clear();
  };
}
