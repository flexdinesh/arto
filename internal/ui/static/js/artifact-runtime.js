// Only theme and motion preferences cross the artifact boundary. The port
// deliberately exposes no navigation, clipboard, storage, or account API.
(() => {
  "use strict";
  const expectedParent = new URL(document.URL).origin;
  let initialized = false;
  const announce = () => {
    if (!initialized && window.parent !== window) window.parent.postMessage({ type: "arto:artifact:ready" }, expectedParent);
  };
  const apply = (data) => {
    if (!data || data.type !== "environment" || !data.tokens || typeof data.tokens !== "object") return;
    const scheme = data.scheme === "dark" ? "dark" : "light";
    const reducedMotion = data.reducedMotion === true;
    const root = document.documentElement;
    root.dataset.scheme = scheme;
    root.dataset.reducedMotion = String(reducedMotion);
    // Custom artifacts receive preferences without forced styling. The kit
    // owns color-scheme and token forwarding only when explicitly requested.
    if (root.dataset.artoKit === "v1") {
      root.style.colorScheme = scheme;
      for (const [name, value] of Object.entries(data.tokens)) {
        if (/^--(?:color|font|text|leading|tracking|spacing|tap|control|duration|ease)-[a-z0-9-]+$/.test(name) &&
            typeof value === "string" && value.length < 1024) root.style.setProperty(name, value);
      }
    }
    window.dispatchEvent(new CustomEvent("arto:environment", { detail: { scheme, reducedMotion } }));
  };
  window.addEventListener("message", (event) => {
    if (initialized || window.parent === window || event.source !== window.parent || event.origin !== expectedParent) return;
    if (event.data?.type === "arto:artifact:hello") {
      announce();
      return;
    }
    if (event.data?.type !== "arto:artifact:init" || event.ports.length !== 1) return;
    initialized = true;
    const port = event.ports[0];
    port.onmessage = (message) => apply(message.data);
    port.start();
    apply(event.data.environment);
    port.postMessage({ type: "ready" });
    window.addEventListener("pagehide", (event) => {
      if (!event.persisted) port.close();
    }, { once: true });
  });
  announce();
})();
