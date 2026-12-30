// Only environment data crosses into authored HTML. App controls stay here.
const tokenNames = [
  "--color-surface", "--color-surface-2", "--color-surface-3", "--color-text", "--color-text-2", "--color-text-3",
  "--color-accent", "--color-border", "--color-border-strong", "--color-danger", "--color-focus",
  "--color-accent-solid", "--color-accent-solid-hover", "--color-accent-ink",
  "--font-sans", "--text-md", "--text-sm", "--text-meta", "--leading-normal",
  "--spacing-1", "--spacing-2", "--spacing-3", "--spacing-4", "--spacing-5", "--spacing-6", "--spacing-7", "--spacing-8",
  "--tap-min", "--duration-base", "--ease-out",
];
const motion = window.matchMedia("(prefers-reduced-motion: reduce)");
const initialized = new WeakSet();

function environment(frame) {
  const computed = getComputedStyle(document.documentElement);
  // Published pages keep the sizes they were written for.
  const tokens = {
    "--font-mono": computed.getPropertyValue("--font-artifact-mono").trim(),
    "--control-h": computed.getPropertyValue("--artifact-control-h").trim(),
    "--leading-prose": computed.getPropertyValue("--artifact-leading-prose").trim(),
  };
  for (const name of tokenNames) tokens[name] = computed.getPropertyValue(name).trim();
  return { type: "environment", scheme: (frame.dataset.scheme || document.documentElement.dataset.scheme) === "dark" ? "dark" : "light", reducedMotion: motion.matches, tokens };
}

/**
 * Sends the environment to a sandboxed artifact frame until it is disposed.
 * A frame's own data-scheme overrides the page's theme.
 * @param {HTMLIFrameElement} frame
 */
export function bindFrame(frame) {
  if (initialized.has(frame)) return;
  initialized.add(frame);
  const controller = new AbortController();
  const themeObserver = new MutationObserver(() => sendEnvironment());
  let port;
  let loads = 0;
  const close = () => {
    controller.abort();
    port?.close();
    themeObserver.disconnect();
  };
  const sendEnvironment = () => port?.postMessage(environment(frame));
  const hello = () => frame.contentWindow?.postMessage({ type: "arto:artifact:hello" }, "*");
  window.addEventListener("message", (event) => {
    if (event.source !== frame.contentWindow || event.origin !== "null" || event.data?.type !== "arto:artifact:ready" || port) return;
    const channel = new MessageChannel();
    port = channel.port1;
    frame.setAttribute("data-ready", "");
    // A child may acknowledge readiness, but cannot request app operations.
    port.start();
    frame.contentWindow?.postMessage({ type: "arto:artifact:init", environment: environment(frame) }, "*", [channel.port2]);
  }, { signal: controller.signal });
  frame.addEventListener("load", () => {
    loads++;
    frame.setAttribute("data-ready", "");
    if (loads > 1) {
      close(); // Never initialize a document an artifact navigated to.
      return;
    }
    hello();
  }, { signal: controller.signal });
  document.addEventListener("arto:theme", sendEnvironment, { signal: controller.signal });
  for (const node of [document.documentElement, frame]) themeObserver.observe(node, { attributes: true, attributeFilter: ["data-scheme"] });
  motion.addEventListener("change", sendEnvironment, { signal: controller.signal });
  window.addEventListener("pagehide", (event) => { if (!event.persisted) close(); }, { signal: controller.signal });
  frame.addEventListener("arto:artifact:dispose", close, { once: true });
  hello();
}
