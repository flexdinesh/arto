import { watchOverflow } from "./overflow.js";

// Standalone Mermaid files arrive as SVG. Keep browser scrolling, pinch
// zoom and links native, and add a mouse drag for large diagrams.
export function enhanceDiagrams() {
  if (!("ResizeObserver" in window)) return;
  for (const view of document.querySelectorAll(".diagram-view")) {
    const svg = view.querySelector(".ondine-diagram > svg");
    const tools = view.closest(".md-diagram")?.querySelector(".diagram-tools");
    if (svg && tools) enhance(view, svg, tools);
  }
}

function enhance(view, svg, tools) {
  const { width, height } = svg.viewBox.baseVal;
  if (!width || !height) return;
  const zoomOut = tools.querySelector("[data-zoom-out]");
  const zoomIn = tools.querySelector("[data-zoom-in]");
  const output = tools.querySelector("output");
  let scale = 1;
  let minimum = 0;
  const maximum = 4;

  function zoom(next) {
    // Preserve the point at the center even when just one axis overflows.
    const x = (view.scrollLeft + view.clientWidth / 2 - view.scrollWidth / 2) / scale;
    const y = (view.scrollTop + view.clientHeight / 2 - view.scrollHeight / 2) / scale;
    scale = Math.min(maximum, Math.max(minimum, next));
    svg.style.width = width * scale + "px";
    view.scrollLeft = (view.scrollWidth - view.clientWidth) / 2 + x * scale;
    view.scrollTop = (view.scrollHeight - view.clientHeight) / 2 + y * scale;
    view.classList.toggle("is-pannable", view.scrollWidth > view.clientWidth || view.scrollHeight > view.clientHeight);
    watchOverflow(view);
    output.value = Math.round(scale * 100) + "%";
    zoomOut.disabled = scale === minimum;
    zoomIn.disabled = scale === maximum;
  }

  function resize() {
    const padding = parseFloat(getComputedStyle(svg.parentElement).paddingLeft) * 2;
    const next = Math.min(1, (view.clientWidth - padding) / width, (view.clientHeight - padding) / height);
    if (next <= 0) return;
    const previous = minimum;
    minimum = next;
    if (previous) {
      // Keep Fit responsive and preserve manual zoom and pan when mobile
      // browser controls change the viewport height.
      zoom(scale === previous ? minimum : scale);
      return;
    }
    // Avoid shrinking labels to a few pixels on wide or tall diagrams.
    // Start at the beginning at natural size. Fit always shows the overview.
    if (minimum < 0.75) {
      zoom(1);
      view.scrollTo(0, 0);
    } else {
      zoom(minimum);
    }
  }

  zoomIn.addEventListener("click", () => zoom(scale * 1.5));
  zoomOut.addEventListener("click", () => zoom(scale / 1.5));
  tools.querySelector("[data-fit]").addEventListener("click", () => zoom(minimum));
  view.addEventListener("pointerdown", (event) => {
    if (event.pointerType !== "mouse" || event.button !== 0 || event.target.closest("a") ||
        !view.classList.contains("is-pannable")) return;
    view.setPointerCapture(event.pointerId);
    const left = view.scrollLeft + event.clientX;
    const top = view.scrollTop + event.clientY;
    function drag(move) {
      view.scrollLeft = left - move.clientX;
      view.scrollTop = top - move.clientY;
    }
    view.addEventListener("pointermove", drag);
    view.addEventListener("lostpointercapture", () => view.removeEventListener("pointermove", drag), { once: true });
  });

  tools.hidden = false;
  view.classList.add("is-ready");
  new ResizeObserver(resize).observe(view, { box: "border-box" });
}
