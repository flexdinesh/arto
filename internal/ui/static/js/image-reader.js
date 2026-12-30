// Binds one viewer. signal ends the listeners that outlive its elements.
export function bindImageViewer(viewer, index, signal) {
  const tools = viewer.querySelector("[data-image-controls]");
  const stage = viewer.querySelector("[data-image-stage]");
  const canvas = viewer.querySelector("[data-image-canvas]");
  const poster = viewer.querySelector("[data-image-poster]");
  // A picture keeps its reduced-motion source when the still comes back.
  const still = poster.closest("picture") ?? poster;
  const scaleLabel = viewer.querySelector("[data-image-scale]");
  const panControls = viewer.querySelector("[data-image-pan]");
  const status = viewer.querySelector("[data-image-status]");
  const error = viewer.querySelector("[data-image-error]");
  const help = viewer.querySelector("[data-image-help]");
  const appBar = viewer.closest(".art-page")?.querySelector(".art-bar");
  const buttons = Object.fromEntries(Array.from(tools.querySelectorAll("[data-image-action]"), (button) => [button.dataset.imageAction, button]));
  const motion = matchMedia("(prefers-reduced-motion: reduce)");
  const width = Number(viewer.dataset.width);
  const height = Number(viewer.dataset.height);
  let mode = "fit";
  let scale = 1;
  let x = 0;
  let y = 0;
  let detail;
  let detailRequest;
  let animation;
  const pointers = new Map();

  const fitScale = () => Math.min(1, stage.clientWidth / width, stage.clientHeight / height);
  const minScale = () => fitScale() / 2;
  const maxScale = 8;
  const directions = {
    left: [1, 0],
    up: [0, 1],
    down: [0, -1],
    right: [-1, 0],
  };

  function render() {
    if (mode === "fit") scale = fitScale();
    const limitX = mode === "fit" ? 0 : Math.max(0, (width * scale - stage.clientWidth) / 2);
    const limitY = mode === "fit" ? 0 : Math.max(0, (height * scale - stage.clientHeight) / 2);
    x = Math.max(-limitX, Math.min(limitX, x));
    y = Math.max(-limitY, Math.min(limitY, y));
    canvas.style.width = `${width * scale}px`;
    canvas.style.height = `${height * scale}px`;
    canvas.style.transform = `translate(${x}px, ${y}px)`;
    const pannable = limitX > 0 || limitY > 0;
    stage.toggleAttribute("data-image-pannable", pannable);
    panControls.hidden = !pannable;
    buttons.left.setAttribute("aria-disabled", String(x >= limitX));
    buttons.up.setAttribute("aria-disabled", String(y >= limitY));
    buttons.down.setAttribute("aria-disabled", String(y <= -limitY));
    buttons.right.setAttribute("aria-disabled", String(x <= -limitX));
    buttons.fit.setAttribute("aria-pressed", String(mode === "fit"));
    buttons.actual.setAttribute("aria-pressed", String(mode === "actual"));
    buttons.out.disabled = scale <= minScale();
    buttons.in.disabled = scale >= maxScale;
    scaleLabel.value = `${Math.round(scale * 1000) / 10}%`;
  }

  function panBy(dx, dy) {
    if (!stage.hasAttribute("data-image-pannable")) return false;
    const oldX = x;
    const oldY = y;
    x += dx;
    y += dy;
    render();
    return x !== oldX || y !== oldY;
  }

  function imageFor(url) {
    const image = new Image();
    image.alt = poster.alt;
    image.draggable = false;
    image.src = url;
    return image;
  }

  function loadDetail() {
    if (detail || detailRequest || !viewer.dataset.detail) return;
    const request = imageFor(viewer.dataset.detail);
    detailRequest = request;
    request.decode().then(() => {
      detail = request;
      if (!animation && mode !== "fit") canvas.replaceChildren(detail);
    }).catch(() => {
      if (mode !== "fit") status.textContent = "Full-resolution preview unavailable. Reload to try again.";
    }).finally(() => { detailRequest = undefined; });
  }

  function zoom(next, px = 0, py = 0, dx = 0, dy = 0) {
    const bounded = Math.max(minScale(), Math.min(maxScale, next));
    const ratio = bounded / scale;
    x = px + (x - px) * ratio + dx;
    y = py + (y - py) * ratio + dy;
    mode = "zoom";
    scale = bounded;
    if (scale > fitScale()) {
      if (detail && !animation) canvas.replaceChildren(detail);
      else loadDetail();
    }
    render();
  }

  function reset(nextMode) {
    x = 0;
    y = 0;
    mode = nextMode;
    if (mode === "actual") {
      scale = 1;
      loadDetail();
    }
    if (!animation) canvas.replaceChildren(mode === "actual" && detail ? detail : still);
    render();
  }

  function stop() {
    if (!animation) return;
    const current = animation;
    animation = undefined;
    canvas.replaceChildren(mode === "fit" ? still : (detail || still));
    current.removeAttribute("src");
    buttons.play.querySelector("[data-image-play-label]").textContent = "Play";
    status.textContent = "";
  }

  function play() {
    if (animation) {
      stop();
      return;
    }
    const request = imageFor(viewer.dataset.animation);
    animation = request;
    buttons.play.querySelector("[data-image-play-label]").textContent = "Stop";
    status.textContent = "Loading animation…";
    request.addEventListener("load", () => {
      if (animation !== request) return;
      canvas.replaceChildren(request);
      status.textContent = "";
    }, { once: true });
    request.addEventListener("error", () => {
      if (animation !== request) return;
      stop();
      status.textContent = "Animation unavailable. Reload to try again.";
    }, { once: true });
  }

  function ready() {
    if (!poster.naturalWidth) {
      error.hidden = false;
      canvas.hidden = true;
      tools.hidden = true;
      return;
    }
    tools.inert = false;
    canvas.setAttribute("data-image-positioned", "");
    help.id = `image-help-${index}`;
    stage.tabIndex = 0;
    stage.setAttribute("role", "region");
    stage.setAttribute("aria-label", "Image canvas");
    stage.setAttribute("aria-describedby", help.id);
    stage.setAttribute("aria-keyshortcuts", "0 1 + - ArrowLeft ArrowRight ArrowUp ArrowDown");
    render();
    const resize = new ResizeObserver(render);
    resize.observe(stage);
    if (appBar) {
      const pinBelowBar = () => {
        const top = parseFloat(getComputedStyle(appBar).top) || 0;
        viewer.style.setProperty("--image-toolbar-top", `${top + appBar.offsetHeight}px`);
      };
      new ResizeObserver(pinBelowBar).observe(appBar);
      window.addEventListener("resize", pinBelowBar);
      pinBelowBar();
    }
  }

  buttons.fit.addEventListener("click", () => reset("fit"));
  buttons.actual.addEventListener("click", () => reset("actual"));
  buttons.out.addEventListener("click", () => zoom(scale / 1.25));
  buttons.in.addEventListener("click", () => zoom(scale * 1.25));
  for (const [direction, [dx, dy]] of Object.entries(directions)) {
    const button = buttons[direction];
    button.addEventListener("click", () => {
      if (button.getAttribute("aria-disabled") !== "true") {
        panBy(dx * stage.clientWidth * 0.75, dy * stage.clientHeight * 0.75);
      }
    });
  }
  buttons.checker.addEventListener("click", () => {
    buttons.checker.setAttribute("aria-pressed", String(canvas.toggleAttribute("data-image-checker")));
  });
  buttons.play?.addEventListener("click", play);
  motion.addEventListener("change", (event) => { if (event.matches) stop(); }, { signal });
  document.addEventListener("visibilitychange", () => { if (document.hidden) stop(); }, { signal });
  window.addEventListener("pagehide", stop, { signal });

  stage.addEventListener("keydown", (event) => {
    if (event.altKey || event.ctrlKey || event.metaKey) return;
    if (event.key.startsWith("Arrow")) {
      const direction = directions[event.key.slice(5).toLowerCase()];
      const step = event.shiftKey ? 120 : 40;
      if (direction && panBy(direction[0] * step, direction[1] * step)) event.preventDefault();
      return;
    }
    switch (event.key) {
    case "0": reset("fit"); break;
    case "1": reset("actual"); break;
    case "+": case "=": zoom(scale * 1.25); break;
    case "-": zoom(scale / 1.25); break;
    default: return;
    }
    event.preventDefault();
  });

  stage.addEventListener("pointerdown", (event) => {
    if (!stage.hasAttribute("data-image-pannable") || event.button !== 0 || pointers.size >= 2) return;
    pointers.set(event.pointerId, [event.clientX, event.clientY]);
    stage.setPointerCapture(event.pointerId);
    stage.focus({ preventScroll: true });
    stage.setAttribute("data-image-dragging", "");
  });
  stage.addEventListener("pointermove", (event) => {
    const before = pointers.get(event.pointerId);
    if (!before) return;
    const [cx, cy] = [event.clientX, event.clientY];
    pointers.set(event.pointerId, [cx, cy]);
    const dx = cx - before[0];
    const dy = cy - before[1];
    if (pointers.size === 2) {
      const other = Array.from(pointers.entries()).find(([id]) => id !== event.pointerId)?.[1];
      if (!other) return;
      const initial = Math.hypot(before[0] - other[0], before[1] - other[1]);
      const distance = Math.hypot(cx - other[0], cy - other[1]);
      const bounds = stage.getBoundingClientRect();
      const px = (before[0] + other[0]) / 2 - bounds.left - bounds.width / 2;
      const py = (before[1] + other[1]) / 2 - bounds.top - bounds.height / 2;
      zoom(scale * distance / Math.max(1, initial), px, py, dx / 2, dy / 2);
      return;
    }
    panBy(dx, dy);
  });
  stage.addEventListener("lostpointercapture", (event) => {
    pointers.delete(event.pointerId);
    if (!pointers.size) stage.removeAttribute("data-image-dragging");
  });

  if (poster.complete) ready();
  else {
    poster.addEventListener("load", ready, { once: true });
    poster.addEventListener("error", ready, { once: true });
  }
}

document.querySelectorAll("[data-image-viewer]:not([data-media-viewer] *)").forEach((viewer, index) => bindImageViewer(viewer, index));
