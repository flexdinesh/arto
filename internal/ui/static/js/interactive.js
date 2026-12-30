// Post-authored code runs only in the opaque-origin sandbox, never this page.
// A component's plain HTML explanation remains useful if enhancement fails.
const initialized = new WeakSet();
const tokenNames = [
  "--color-surface", "--color-surface-2", "--color-surface-3",
  "--color-text", "--color-text-2", "--color-text-3",
  "--color-accent", "--color-border", "--color-border-strong", "--color-danger",
  "--color-accent-solid", "--color-accent-solid-hover", "--color-accent-ink",
  "--font-sans", "--text-md", "--text-sm", "--text-meta",
  "--leading-normal", "--spacing-1", "--spacing-2", "--spacing-3", "--spacing-4",
  "--spacing-5", "--spacing-6", "--spacing-7", "--spacing-8",
  "--tap-min", "--duration-base", "--ease-out",
];
const reducedMotion = window.matchMedia("(prefers-reduced-motion: reduce)");

function environment(section) {
  const computed = getComputedStyle(section);
  // Published sections keep the sizes they were written for.
  const tokens = {
    "--font-mono": computed.getPropertyValue("--font-artifact-mono").trim(),
    "--control-h": computed.getPropertyValue("--artifact-control-h").trim(),
    "--leading-prose": computed.getPropertyValue("--artifact-leading-prose").trim(),
  };
  for (const name of tokenNames) tokens[name] = computed.getPropertyValue(name).trim();
  return {
    type: "environment",
    scheme: document.documentElement.dataset.scheme === "dark" ? "dark" : "light",
    reducedMotion: reducedMotion.matches,
    tokens,
  };
}

function payloadOf(template) {
  const payload = JSON.parse(template.content.textContent ?? "");
  if (payload && typeof payload === "object") {
    payload.css ??= "";
    payload.js ??= "";
  }
  if (!payload || payload.version !== 1 || typeof payload.title !== "string" ||
      typeof payload.html !== "string" || typeof payload.css !== "string" ||
      typeof payload.js !== "string") throw new Error("Invalid interactive section");
  return payload;
}

function enhance(section) {
  const template = section.querySelector(".post-component__payload");
  const mount = section.querySelector(".post-component__mount");
  const fallback = section.querySelector(".post-component__fallback");
  const config = section.closest("[data-component-runtime]") ?? document.querySelector("[data-component-runtime]");
  if (!(template instanceof HTMLTemplateElement) || !mount || !fallback || !config) return;
  let payload;
  let runtime;
  try {
    payload = payloadOf(template);
    runtime = new URL(config.getAttribute("data-component-runtime"), window.location.href);
    if (runtime.origin !== window.location.origin || runtime.pathname !== "/static/interactive.html") return;
  } catch {
    return; // The server-rendered explanation is already the failure state.
  }
  initialized.add(section);

  const frame = document.createElement("iframe");
  frame.className = "post-component__frame";
  frame.title = payload.title;
  frame.setAttribute("sandbox", "allow-scripts");
  frame.setAttribute("referrerpolicy", "no-referrer");
  frame.setAttribute("allow", "camera 'none'; microphone 'none'; geolocation 'none'; clipboard-read 'none'; clipboard-write 'none'");
  frame.src = runtime.href;
  // Keep the frame in layout while initializing, so scripts can measure its
  // actual width. Visibility changes only after the bootstrap reports ready.
  frame.style.visibility = "hidden";
  frame.setAttribute("aria-hidden", "true");
  const channel = new MessageChannel();
  let ready = false;
  let finished = false;
  let loaded = false;
  // The text folds away at once and comes back if the view fails, so it never
  // flashes before the view replaces it.
  const explanation = document.createElement("details");
  explanation.className = "post-component__description";
  const summary = document.createElement("summary");
  summary.textContent = "Read explanation";
  mount.classList.add("skeleton-box");
  mount.after(explanation);
  explanation.append(summary, fallback);
  const controller = new AbortController();
  const updateEnvironment = () => channel.port1.postMessage(environment(section));
  const fail = () => {
    if (finished) return;
    finished = true;
    window.clearTimeout(timeout);
    controller.abort();
    channel.port1.close();
    frame.remove();
    mount.classList.remove("skeleton-box");
    explanation.replaceWith(fallback);
    const note = document.createElement("p");
    note.className = "post-component__error";
    note.textContent = "Interactive view unavailable. The explanation is shown below.";
    fallback.before(note);
  };
  const timeout = window.setTimeout(fail, 10000);
  channel.port1.onmessage = (event) => {
    const data = event.data;
    if (finished || !data || typeof data !== "object") return;
    if (data.type === "error") {
      fail();
    } else if (data.type === "resize" && Number.isFinite(data.height) &&
               Number.isFinite(data.width) && data.width > 0 && Math.abs(data.width - frame.clientWidth) <= 2) {
      // Ignore measurements from a transient/stale child viewport. The next
      // observer entry at the actual frame width supplies its usable height.
      frame.style.height = `${Math.max(160, Math.min(1200, Math.ceil(data.height)))}px`;
    } else if (data.type === "ready" && !ready) {
      ready = true;
      window.clearTimeout(timeout);
      frame.style.visibility = "visible";
      frame.removeAttribute("aria-hidden");
      mount.classList.remove("skeleton-box");
    }
  };
  frame.addEventListener("load", () => {
    // A second load means the authored document navigated away. Never send
    // its payload again to a replacement document.
    if (loaded) {
      fail();
      return;
    }
    loaded = true;
    frame.contentWindow?.postMessage({ type: "arto:init", payload, environment: environment(section) }, "*", [channel.port2]);
  }, { signal: controller.signal });
  document.addEventListener("arto:theme", updateEnvironment, { signal: controller.signal });
  reducedMotion.addEventListener("change", updateEnvironment, { signal: controller.signal });
  window.addEventListener("pagehide", (event) => {
    if (event.persisted) return; // Keep live ports when restored from bfcache.
    controller.abort();
    channel.port1.close();
    window.clearTimeout(timeout);
  }, { signal: controller.signal });
  mount.append(frame);
}

export function enhanceComponents(root = document) {
  for (const section of root.querySelectorAll("[data-post-component]")) {
    if (!initialized.has(section)) enhance(section);
  }
}
