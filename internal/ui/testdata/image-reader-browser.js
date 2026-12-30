const assert = (condition, message) => { if (!condition) throw new Error(message); };
const wait = async (condition, message) => {
  for (let i = 0; i < 180; i++) {
    if (condition()) return;
    await new Promise(requestAnimationFrame);
  }
  throw new Error(message);
};
const send = (passed, detail) => fetch("/result", { method: "POST", body: JSON.stringify({ passed, detail }) });

try {
  const [viewer, small, portrait] = document.querySelectorAll("[data-image-viewer]");
  const stage = viewer.querySelector("[data-image-stage]");
  const canvas = viewer.querySelector("[data-image-canvas]");
  const tools = viewer.querySelector("[data-image-controls]");
  const imageURL = () => new URL(canvas.querySelector("img").src).pathname;
  const action = (name) => tools.querySelector(`[data-image-action="${name}"]`);
  const percent = () => parseFloat(tools.querySelector("[data-image-scale]").value);
  const bounds = () => canvas.getBoundingClientRect();
  const key = (value, target = stage) => target.dispatchEvent(new KeyboardEvent("keydown", { key: value, bubbles: true, cancelable: true }));
  await wait(() => !tools.inert && !small.querySelector("[data-image-controls]").inert, "Viewer controls did not initialize");
  assert(imageURL() === "/poster" && canvas.querySelector("img").alt === "A blue rectangle", "Initial view did not use the accessible static poster");
  assert(matchMedia("(prefers-reduced-motion: reduce)").matches, "Reduced motion fixture was not active");
  assert(!performance.getEntriesByType("resource").some((r) => /\/(animation|detail|original)$/.test(r.name)), "Viewer loaded extra data before a user action");
  const smallCanvas = small.querySelector("[data-image-canvas]");
  assert(smallCanvas.getBoundingClientRect().width === 24, `Fit enlarged a small image (${smallCanvas.getBoundingClientRect().width}px, style ${smallCanvas.getAttribute("style")})`);
  assert(bounds().width <= stage.clientWidth && percent() < 100, "Fit left a wide image outside the stage");
  assert(getComputedStyle(stage).touchAction === "auto", "Fit suppressed native touch scrolling");
  assert(key("ArrowDown") && tools.querySelector("[data-image-pan]").hidden, "Fit trapped page navigation or showed inactive pan controls");
  action("actual").click();
  const computed = getComputedStyle(canvas);
  assert(percent() === 100 && bounds().width === 960, `Actual size did not use the original dimensions (${percent()}%, ${bounds().width}px, ${computed.position}, ${computed.inlineSize}, max ${computed.maxInlineSize}, ${canvas.outerHTML})`);
  await wait(() => imageURL() === "/detail", "Full-size canonical detail did not replace the poster");
  const beforePan = bounds().x;
  stage.focus();
  key("ArrowRight");
  assert(bounds().x < beforePan && document.activeElement === stage, "Keyboard pan moved focus or failed to move the image");
  assert(getComputedStyle(stage).touchAction === "none", "Zoomed image did not enable image gestures");
  for (const direction of ["left", "right", "up", "down"]) {
    const button = action(direction);
    assert(button.getBoundingClientRect().width >= 44 && button.getBoundingClientRect().height >= 44, "Pan control is too small for touch");
    assert(button.getAttribute("aria-disabled") === "false", `Pan ${direction} could not start`);
    for (let i = 0; i < 10 && button.getAttribute("aria-disabled") !== "true"; i++) button.click();
    assert(button.getAttribute("aria-disabled") === "true", `Tap controls did not reach the ${direction} edge`);
    const edge = stage.getBoundingClientRect();
    assert(Math.abs(bounds()[direction === "up" ? "top" : direction === "down" ? "bottom" : direction] -
      edge[direction === "up" ? "top" : direction === "down" ? "bottom" : direction]) < 2, `Tap controls missed the ${direction} edge`);
  }
  key("+");
  assert(percent() > 100, "Keyboard zoom did not increase scale");
  key("0");
  // Layout can settle while detail loads. Fit must use the current stage,
  // including after a resize, rather than the scale from the first paint.
  const fitWidth = Math.min(stage.clientWidth, stage.clientHeight * 2, 960);
  assert(action("fit").getAttribute("aria-pressed") === "true" && imageURL() === "/poster" &&
    Math.abs(bounds().width - fitWidth) < 1 && percent() === Math.round(fitWidth / 960 * 1000) / 10,
    `Keyboard reset failed to restore Fit (${percent()}%, ${bounds().width}px, expected ${fitWidth}px, ${imageURL()})`);

  // Exercise touch geometry with two pointer streams. A synthetic event in
  // Chromium has no active device pointer for the capture API to own.
  action("actual").click();
  stage.setPointerCapture = () => {};
  const touch = (type, id, x) => stage.dispatchEvent(new PointerEvent(type, {
    pointerId: id, pointerType: "touch", button: 0, clientX: x, clientY: 120, bubbles: true,
  }));
  touch("pointerdown", 1, 100);
  touch("pointerdown", 2, 160);
  touch("pointermove", 2, 260);
  assert(percent() > 100, "Pinch did not zoom on the image canvas");
  touch("lostpointercapture", 1, 100);
  const beforeDrag = bounds().x;
  touch("pointermove", 2, 230);
  assert(bounds().x < beforeDrag, "Touch drag did not pan after a pinch");
  touch("lostpointercapture", 2, 230);
  action("fit").click();

  action("checker").click();
  assert(action("checker").getAttribute("aria-pressed") === "true" && canvas.hasAttribute("data-image-checker"), "Checkerboard did not toggle");
  action("play").click();
  await wait(() => imageURL() === "/animation", "Explicit Play did not load the animation");
  assert(action("play").textContent.trim() === "Stop", "Playing control did not offer Stop");
  action("play").click();
  assert(imageURL() === "/poster", "Stop did not restore the static poster");
  assert(viewer.scrollWidth <= viewer.clientWidth + 2, "Viewer controls overflow a narrow column");
  const portraitStage = portrait.querySelector("[data-image-stage]");
  viewer.parentElement.style.width = "483px";
  stage.style.blockSize = "300px";
  portraitStage.style.blockSize = "481px";
  await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  assert(stage.clientWidth === 481 && portraitStage.clientHeight === 481, "Fractional Fit fixtures have the wrong sizes");
  for (const [fitStage, arrow] of [[stage, "ArrowLeft"], [portraitStage, "ArrowDown"]]) {
    assert(getComputedStyle(fitStage).touchAction === "auto" && key(arrow, fitStage), "Fractional Fit captured pointer or keyboard navigation");
    assert(fitStage.closest("[data-image-viewer]").querySelector("[data-image-pan]").hidden, "Fractional Fit exposed pan controls");
  }
  await send(true, "Fit, actual size, keyboard and touch pan and zoom, four tap edges, checkerboard, and reduced-motion playback passed.");
} catch (error) {
  await send(false, error.stack || String(error));
}
