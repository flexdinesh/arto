// arto public site enhancements. Everything here is optional: pages are
// complete without JavaScript (the owner's Copy link button stays hidden). Load with <script type="module" src="…">.
// Theme handling lives in theme.js (a classic script in <head>).

import { watchOverflow } from "./overflow.js";
import { enhanceComponents } from "./interactive.js";
import { enhanceDiagrams } from "./diagrams.js";
import { enhanceSlides } from "./slides.js";
import { announce, copyText } from "./clipboard.js";
import "./source-viewer.js";
enhanceComponents();
enhanceSlides();
enhanceDiagrams();
import "./pwa.js"; // service worker on signed-in pages

// Wide diagrams and slide charts scroll sideways on phones: fade the clipped edge.
for (const diagram of document.querySelectorAll(".ondine-diagram, .slide .post-chart__plot")) {
  if (diagram instanceof HTMLElement && !diagram.closest(".diagram-view")) watchOverflow(diagram);
}

const ICON_COPY =
  '<svg class="icon icon--sm" viewBox="0 0 24 24" aria-hidden="true"><rect x="8.5" y="8.5" width="12.5" height="12.5" rx="2.6"/><path d="M15.5 5.5A2.5 2.5 0 0 0 13 3H5.5A2.5 2.5 0 0 0 3 5.5V13a2.5 2.5 0 0 0 2.5 2.5"/></svg>';
const ICON_CHECK =
  '<svg class="icon icon--sm" viewBox="0 0 24 24" aria-hidden="true"><path d="M20 6.5 9 17.5l-5-5"/></svg>';

// ---------- code blocks: wrapper, language label, copy button ----------
function languageOf(pre) {
  if (pre.dataset.lang) return pre.dataset.lang;
  const code = pre.querySelector("code");
  const match = code?.className.match(/(?:^|\s)language-([\w+#-]+)/);
  return match ? match[1] : "";
}

function enhanceCode(root) {
  for (const pre of root.querySelectorAll(".prose pre")) {
    // The renderer wraps fences as <div class="code-block" data-lang="go"><pre class="chroma">…
    // Wrap any bare <pre> the same way so the copy button sits outside the scroller.
    let wrap = pre.parentElement;
    if (!wrap || !wrap.classList.contains("code-block")) {
      wrap = document.createElement("div");
      wrap.className = "code-block";
      const lang = languageOf(pre);
      if (lang) wrap.dataset.lang = lang;
      pre.replaceWith(wrap);
      wrap.append(pre);
    }
    if (wrap.querySelector(".code-copy")) continue;
    const lang = wrap.dataset.lang;
    const button = document.createElement("button");
    button.type = "button";
    button.className = "code-copy";
    button.innerHTML = `${ICON_COPY}<span>Copy</span>`;
    button.setAttribute("aria-label", lang ? `Copy ${lang} code` : "Copy code");
    wrap.append(button);
  }
}

document.addEventListener("click", async (event) => {
  const button = event.target instanceof Element ? event.target.closest(".code-copy") : null;
  if (!button) return;
  const pre = button.parentElement?.querySelector("pre");
  if (!pre) return;
  const code = pre.querySelector("code") ?? pre;
  const label = button.querySelector("span");
  try {
    await copyText(code.innerText.replace(/\n$/, ""));
    button.classList.add("is-copied");
    button.innerHTML = `${ICON_CHECK}<span>Copied</span>`;
    announce("Code copied to clipboard");
  } catch {
    if (label) label.textContent = "Press Ctrl+C";
    announce("Copy failed. Select the code and copy it manually.");
  }
  window.clearTimeout(Number(button.dataset.timer));
  button.dataset.timer = String(window.setTimeout(() => {
    button.classList.remove("is-copied");
    button.innerHTML = `${ICON_COPY}<span>Copy</span>`;
  }, 1800));
});

// ---------- image zoom ----------
let zoomDialog;
function openZoom(img) {
  if (!zoomDialog) {
    zoomDialog = document.createElement("dialog");
    zoomDialog.className = "zoom";
    zoomDialog.setAttribute("aria-label", "Image");
    zoomDialog.innerHTML =
      '<button type="button" class="icon-btn zoom__close" aria-label="Close image"><svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><path d="m5.5 5.5 13 13"/><path d="m18.5 5.5-13 13"/></svg></button>' +
      '<figure><picture><img class="zoom__img" alt=""></picture><figcaption class="zoom__caption"></figcaption></figure>';
    zoomDialog.addEventListener("click", (event) => {
      if (event.target === zoomDialog || (event.target instanceof Element && event.target.closest(".zoom__close"))) {
        zoomDialog.close();
      }
    });
    document.body.append(zoomDialog);
  }
  const big = zoomDialog.querySelector(".zoom__img");
  const caption = zoomDialog.querySelector(".zoom__caption");
  // Keep native picture selection alive while the dialog is open, including
  // a reduced-motion preference change after opening an animated SVG.
  const picture = big.parentElement;
  for (const source of picture.querySelectorAll("source")) source.remove();
  for (const source of img.closest("picture")?.querySelectorAll("source") ?? []) {
    picture.insertBefore(source.cloneNode(true), big);
  }
  big.src = img.src;
  big.alt = img.alt;
  caption.textContent = img.alt;
  caption.hidden = !img.alt;
  zoomDialog.showModal();
}

function enhanceZoom(root) {
  for (const img of root.querySelectorAll("[data-zoomable] img")) {
    if (img.closest("a") || img.classList.contains("zoomable")) continue;
    img.classList.add("zoomable");
    img.tabIndex = 0;
    img.setAttribute("role", "button");
    img.setAttribute("aria-label", img.alt ? `Enlarge image: ${img.alt}` : "Enlarge image");
  }
}
document.addEventListener("click", (event) => {
  const img = event.target instanceof Element ? event.target.closest("img.zoomable") : null;
  if (img instanceof HTMLImageElement) openZoom(img);
});
document.addEventListener("keydown", (event) => {
  const img = event.target;
  if (img instanceof HTMLImageElement && img.classList.contains("zoomable") && (event.key === "Enter" || event.key === " ")) {
    event.preventDefault();
    openZoom(img);
  }
});

// ---------- contents: mark the section being read ----------
function enhanceContents() {
  const links = [...document.querySelectorAll("[data-toc-link]")];
  if (!links.length || !("IntersectionObserver" in window)) return;
  const byId = new Map();
  for (const link of links) {
    const id = decodeURIComponent(link.hash.slice(1));
    const heading = document.getElementById(id);
    if (heading) byId.set(heading, link);
  }
  const headings = [...byId.keys()];
  const visible = new Set();
  let current = null;
  const mark = (link) => {
    if (link === current) return;
    current?.removeAttribute("aria-current");
    link?.setAttribute("aria-current", "location");
    current = link;
  };
  // The band below the sticky header where a heading counts as being read.
  const bandTop = 64;
  const observer = new IntersectionObserver((entries) => {
    for (const entry of entries) {
      if (entry.isIntersecting) visible.add(entry.target);
      else visible.delete(entry.target);
    }
    // The first heading in view wins; between headings, the last one above the band.
    const inView = headings.find((h) => visible.has(h));
    if (inView) {
      mark(byId.get(inView));
      return;
    }
    const passed = headings.filter((h) => h.getBoundingClientRect().top < bandTop);
    mark(passed.length ? byId.get(passed[passed.length - 1]) : null);
  }, { rootMargin: `-${bandTop}px 0px -55% 0px` });
  for (const heading of headings) observer.observe(heading);
}

// ---------- copy link: <button data-copy-text="…" hidden> ----------
function enhanceCopyLinks(root) {
  for (const button of root.querySelectorAll("[data-copy-text]")) {
    if (!(button instanceof HTMLElement)) continue;
    const label = button.querySelector("[data-copy-label]");
    const idle = label?.textContent ?? "";
    button.hidden = false;
    button.addEventListener("click", async () => {
      try {
        await copyText(button.dataset.copyText ?? "");
      } catch {
        announce("Copy failed");
        return;
      }
      if (label) label.textContent = "Copied";
      announce("Link copied to clipboard");
      window.setTimeout(() => { if (label) label.textContent = idle; }, 1800);
    });
  }
}

function enhanceMarkdownPreview(root) {
  for (const scroller of root.querySelectorAll(".md-file__body :is(table, pre)")) {
    const hint = document.createElement("div");
    hint.className = "md-file__scroll-hint";
    hint.setAttribute("aria-hidden", "true");
    hint.textContent = scroller.matches("table") ? "Scroll for more columns" : "Scroll horizontally";
    scroller.before(hint);
    watchOverflow(scroller);
  }
}

// ---------- boot ----------
enhanceCode(document);
enhanceCopyLinks(document);
enhanceMarkdownPreview(document);
enhanceZoom(document);
enhanceContents();
