// Trusted bootstrap, inlined with a CSP hash into interactive.html. The
// document is sandboxed even when opened directly. It has no post data until
// its owning page transfers a private MessagePort once.
(() => {
  "use strict";
  let initialized = false;
  window.addEventListener("message", (event) => {
    if (initialized || window.parent === window || event.source !== window.parent ||
        event.origin !== new URL(document.URL).origin || event.data?.type !== "arto:init" ||
        event.ports.length !== 1) return;
    initialized = true;
    const port = event.ports[0];
    const send = (message) => port.postMessage(message);
    const root = document.getElementById("component");
    const payload = event.data.payload;
    if (payload && typeof payload === "object") {
      payload.css ??= "";
      payload.js ??= "";
    }
    if (!root || !payload || payload.version !== 1 ||
        ![payload.title, payload.html, payload.css, payload.js].every((value) => typeof value === "string")) {
      send({ type: "error" });
      return;
    }
    const style = document.createElement("style");
    style.textContent = `
      :root { color-scheme: light dark; }
      *, *::before, *::after { box-sizing: border-box; }
      html, body { margin: 0; }
      body { color: var(--color-text); background: var(--color-surface); font-family: var(--font-sans); font-size: var(--text-md); line-height: var(--leading-normal); }
      body { font-feature-settings: "cv11", "ss01"; }
      #component { display: flow-root; padding: var(--spacing-4); overflow-wrap: anywhere; }
      button, input, select, textarea { font: inherit; color: inherit; }
      button { cursor: pointer; }
      button:disabled { cursor: default; }
      :focus-visible { outline: 2px solid var(--color-accent); outline-offset: 2px; }
      pre, code { font-family: var(--font-mono); font-variant-ligatures: none; }
      img, svg, canvas { max-width: 100%; }
      ::selection { color: var(--color-surface); background: var(--color-text); }
      @media (prefers-reduced-motion: reduce) { *, *::before, *::after { animation: none !important; transition: none !important; scroll-behavior: auto !important; } }
    `;
    document.head.append(style);
    const applyEnvironment = (data) => {
      if (!data || data.type !== "environment" || typeof data.tokens !== "object" || !data.tokens) return;
      const scheme = data.scheme === "dark" ? "dark" : "light";
      document.documentElement.style.colorScheme = scheme;
      document.documentElement.dataset.scheme = scheme;
      document.documentElement.dataset.reducedMotion = data.reducedMotion === true ? "true" : "false";
      for (const [name, value] of Object.entries(data.tokens)) {
        if (/^--(?:color|font|text|leading|spacing|tap|control|duration|ease)-[a-z0-9-]+$/.test(name) && typeof value === "string" && value.length < 1024) {
          document.documentElement.style.setProperty(name, value);
        }
      }
      window.dispatchEvent(new CustomEvent("arto:environment", { detail: { scheme, reducedMotion: data.reducedMotion === true } }));
    };
    applyEnvironment(event.data.environment);
    port.onmessage = (message) => applyEnvironment(message.data);
    port.start();

    // Author markup is restricted by domain validation too. This additional
    // parse strips executable/document/navigation elements before insertion;
    // all authored script enters through the separate js field and CSP.
    const template = document.createElement("template");
    template.innerHTML = payload.html;
    if (template.content.querySelector("script, iframe, frame, frameset, object, embed, base, meta, link, style, form, template")) {
      send({ type: "error" });
      return;
    }
    for (const element of template.content.querySelectorAll("*")) {
      if ([...element.attributes].some((attribute) => /^on/i.test(attribute.name) ||
          ["srcdoc", "action", "formaction", "target", "autofocus"].includes(attribute.name.toLowerCase()))) {
        send({ type: "error" });
        return;
      }
    }
    document.title = payload.title;
    const authoredStyle = document.createElement("style");
    authoredStyle.textContent = payload.css;
    document.head.append(authoredStyle);
    root.append(template.content);
    let failed = false;
    const fail = () => {
      if (failed) return;
      failed = true;
      send({ type: "error" });
    };
    window.addEventListener("error", fail);
    window.addEventListener("unhandledrejection", fail);
    let lastWidth = -1;
    let lastHeight = -1;
    const resize = (width, height) => {
      if (failed || !Number.isFinite(width) || !Number.isFinite(height) || width <= 0 || height < 0) return;
      height = Math.ceil(height);
      if (width === lastWidth && height === lastHeight) return;
      lastWidth = width;
      lastHeight = height;
      send({ type: "resize", width, height });
    };
    const observer = new ResizeObserver((entries) => {
      // Use the delivered layout size. A second measurement in rAF can be
      // deferred indefinitely for offscreen frames, or see transient capture
      // dimensions after the observation which triggered it.
      const size = entries[0]?.borderBoxSize?.[0];
      // The parent compares against the iframe viewport, not the content box.
      // A classic scrollbar narrows root but not window.innerWidth; reporting
      // root's width makes every valid resize fail the parent's stale-size guard.
      if (size) resize(window.innerWidth, size.blockSize);
    });
    observer.observe(root);
    const ready = () => {
      if (failed) return;
      // Publish an initial size synchronously, even below the fold where
      // browsers throttle animation frames and resize observer delivery.
      const bounds = root.getBoundingClientRect();
      resize(window.innerWidth, bounds.height);
      send({ type: "ready" });
    };
    if (!payload.js.trim()) {
      ready();
      return;
    }
    const source = URL.createObjectURL(new Blob([payload.js], { type: "text/javascript" }));
    const script = document.createElement("script");
    script.src = source;
    script.addEventListener("load", () => {
      URL.revokeObjectURL(source);
      ready();
    }, { once: true });
    script.addEventListener("error", () => {
      URL.revokeObjectURL(source);
      fail();
    }, { once: true });
    document.body.append(script);
  });
})();
