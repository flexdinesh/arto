// The design preview viewer: one screen, option, width and theme at a time, or
// several side by side. The React reader and the page for signed-out readers
// both mount it (ADR 0060). Designs run only in sandboxed frames.
import { bindFrame } from "./artifact-frame.js";
import { copyText } from "./clipboard.js";

/** @typedef {{ key: string, label: string, name: string }} Option */
/** @typedef {{ key: string, name: string, options?: Option[] }} Screen */
/** @typedef {{ screen?: string, option?: string, width?: string, theme?: string, compare?: string }} View */

/** The widths a design is checked at, as CSS pixels. */
const widths = {
  phone: { label: "Phone", icon: "phone", w: 390, h: 844 },
  tablet: { label: "Tablet", icon: "tablet", w: 768, h: 1024 },
  desktop: { label: "Desktop", icon: "monitor", w: 1440, h: 900 },
};
const themes = { light: "Light", dark: "Dark" };
const compares = { widths: ["All widths", "Widths"], options: ["All options", "Options"], screens: ["All screens", "Screens"] };
const captionHeight = 28;
const minStageHeight = 320;
// Below this scale a row of frames is unreadable, so they wrap into columns.
const minRowScale = 0.42;

/**
 * @param {string} tag
 * @param {Record<string, unknown>} [props] attributes; on* are listeners, false and undefined are left out
 * @param {...(Node | string | undefined)} children
 */
function el(tag, props = {}, ...children) {
  const node = document.createElement(tag);
  for (const [name, value] of Object.entries(props)) {
    if (typeof value === "function") node.addEventListener(name.slice(2), value);
    else if (value === true) node.setAttribute(name, "");
    else if (value !== undefined && value !== false) node.setAttribute(name, String(value));
  }
  node.append(...children.filter((child) => child !== undefined));
  return node;
}

/**
 * @param {HTMLElement} root replaced by the viewer
 * @param {object} options
 * @param {string} options.id
 * @param {string} options.title
 * @param {number} options.version
 * @param {Screen[]} options.screens
 * @param {ParentNode} options.icons holds a [data-icon] copy of each icon
 * @param {View} options.view what the address asks for
 * @param {(view: View) => void} options.onChange receives the view to keep in the address
 * @returns {() => void} removes the viewer
 */
export function mountDesign(root, { id, title, version, screens, icons, view, onChange }) {
  const controller = new AbortController();
  const { signal } = controller;
  const mobile = matchMedia("(max-width: 63.999rem)");
  const own = (list, key) => Object.hasOwn(list, key ?? "") ? key : "";
  const state = {
    screen: Math.max(0, screens.findIndex((s) => s.key === view.screen)),
    option: 0,
    width: own(widths, view.width),
    theme: own(themes, view.theme),
    compare: own(compares, view.compare),
    actual: false,
  };
  const screen = () => screens[state.screen];
  const options = () => screen().options ?? [];
  state.option = Math.max(0, options().findIndex((o) => o.key === view.option));
  // The width this device shows at its real size.
  const device = () => (!mobile.matches ? "desktop" : innerWidth < 600 ? "phone" : "tablet");
  const width = () => state.width || device();
  const theme = () => state.theme || (document.documentElement.dataset.scheme === "dark" ? "dark" : "light");
  const compare = () => (state.compare === "options" && options().length < 2 ? "" : state.compare);
  const icon = (name) => icons.querySelector(`[data-icon="${name}"] svg`)?.cloneNode(true) ?? "";

  /** @type {(() => void)[]} */
  const updates = [];

  function change(next) {
    if (next.screen !== undefined && next.screen !== state.screen) state.option = 0;
    if (next.width) state.actual = false;
    Object.assign(state, next);
    update();
    onChange({
      screen: state.screen ? screen().key : undefined,
      option: state.option ? options()[state.option]?.key : undefined,
      width: state.width || undefined,
      theme: state.theme || undefined,
      compare: compare() || undefined,
    });
  }

  // A row of choices. items is read again whenever key changes.
  function segmented(label, className, items, current, pick, key = () => "") {
    const group = el("div", { class: className, role: "group", "aria-label": label });
    let built;
    updates.push(() => {
      if (built !== key()) {
        built = key();
        group.replaceChildren(...items().map((item) => el("button", {
          type: "button", "data-value": item.value, title: item.title, "aria-label": item.title, onclick: () => pick(item.value),
        }, ...item.content)));
      }
      group.hidden = !group.childElementCount;
      for (const button of group.children) button.setAttribute("aria-pressed", String(button.dataset.value === current()));
    });
    return group;
  }
  const pickWidth = (value) => change({ width: value, compare: compare() === "widths" ? "" : state.compare });
  const widthChoices = (content) => () => Object.entries(widths).map(([value, w]) => ({ value, title: `${w.label}, ${w.w}px`, content: content(w) }));
  const optionPicker = (content) => segmented("Option", "segmented design-options",
    () => options().map((o, i) => ({ value: String(i), title: `Option ${o.label}: ${o.name}`, content: content(o) })),
    () => (compare() === "options" ? "" : String(state.option)),
    (value) => change({ option: Number(value), compare: compare() === "options" ? "" : state.compare }),
    () => String(state.screen));

  function pickScreen(index) {
    change({ screen: index, compare: compare() === "screens" ? "" : state.compare });
  }
  function screenButtons(className, content) {
    return screens.map((s, i) => {
      const button = el("button", { type: "button", class: className, onclick: () => pickScreen(i) }, ...content(s));
      updates.push(() => {
        const current = i === state.screen && compare() !== "screens";
        if (current && !button.hasAttribute("aria-current")) button.scrollIntoView?.({ block: "nearest", inline: "nearest" });
        button.toggleAttribute("aria-current", current);
        if (current) button.setAttribute("aria-current", "true");
      });
      return button;
    });
  }

  const toast = el("p", { class: "design-toast", role: "status", hidden: true });
  let toastTimer = 0;
  function reference() {
    const o = options()[state.option];
    const at = compare();
    const native = stage.classList.contains("design-stage--native");
    return [
      `“${title}” v${version}`,
      at === "screens" ? "all screens" : `screen “${screen().name}”`,
      at === "options" ? "all options" : at !== "screens" && o ? `option ${o.label}: ${o.name}` : "",
      at === "widths" ? "all widths" : `${width()} ${native ? stage.clientWidth : widths[width()].w}px`,
      theme(),
    ].filter(Boolean).join(", ");
  }
  async function copyReference(event) {
    const text = reference();
    closeSheets();
    let said = "Reference copied. Paste it to your agent.";
    try {
      await copyText(text, event.currentTarget instanceof Element ? event.currentTarget : undefined);
    } catch {
      said = "Select and copy this reference:";
    }
    toast.replaceChildren(said, el("span", {}, text));
    toast.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = window.setTimeout(() => { toast.hidden = true; }, 5000);
  }

  // Desktop: one bar over the stage.
  const themeButton = el("button", { type: "button", class: "icon-btn", onclick: () => change({ theme: theme() === "dark" ? "light" : "dark" }) });
  updates.push(() => {
    themeButton.replaceChildren(icon(theme() === "dark" ? "moon" : "sun"));
    themeButton.title = `Design theme: ${theme()}`;
    themeButton.setAttribute("aria-label", themeButton.title);
  });
  const compareSelect = el("select", { class: "select", "aria-label": "Compare", onchange: () => change({ compare: compareSelect.value }) },
    el("option", { value: "" }, "One at a time"),
    ...Object.entries(compares).map(([value, [label]]) => el("option", { value }, label)));
  updates.push(() => {
    for (const option of compareSelect.options) option.hidden = option.disabled = !comparable(option.value);
    compareSelect.value = compare();
  });
  const comparable = (value) => (value === "options" ? options().length > 1 : value === "screens" ? screens.length > 1 : true);
  const bar = el("div", { class: "design-bar" },
    el("nav", { class: "design-tabs", "aria-label": "Screens" }, ...screenButtons("design-tabs__tab", (s) => [s.name])),
    el("div", { class: "design-bar__end" },
      optionPicker((o) => [o.label, el("span", { class: "design-options__name" }, o.name)]),
      segmented("Width", "segmented", widthChoices((w) => [icon(w.icon)]), () => (compare() === "widths" ? "" : width()), pickWidth),
      themeButton, compareSelect,
      el("button", { type: "button", class: "icon-btn", title: "Copy reference", "aria-label": "Copy reference", onclick: copyReference }, icon("copy"))));

  // Phones and tablets: a dock under the stage, with the rest in two sheets.
  function sheet(name, about, ...content) {
    const heading = el("h2", { class: "design-sheet__title", tabindex: "-1" }, name);
    const dialog = el("dialog", { class: "design-sheet", "aria-label": name, onclick: (event) => { if (event.target === dialog) dialog.close(); } },
      el("header", { class: "design-sheet__head" }, el("div", {}, heading, el("p", { class: "design-sheet__about" }, about)),
        el("button", { type: "button", class: "icon-btn", "aria-label": "Close", onclick: () => dialog.close() }, icon("x"))),
      ...content);
    return dialog;
  }
  const field = (label, control) => el("section", {}, el("h3", {}, label), control);
  const count = (n, noun) => `${n} ${noun}${n === 1 ? "" : "s"}`;
  const screenSheet = sheet("Screens", count(screens.length, "screen"),
    el("div", { class: "design-sheet__list" }, ...screenButtons("design-sheet__screen", (s) => [
      el("span", {}, s.name, s.options?.length ? el("small", {}, s.options.map((o) => `${o.label}: ${o.name}`).join(", ")) : ""), icon("check")])));
  screenSheet.addEventListener("click", (event) => { if (event.target instanceof Element && event.target.closest(".design-sheet__screen")) screenSheet.close(); });
  const viewSheet = sheet("View", "How this design is shown",
    el("div", { class: "design-sheet__body" },
      field("Width", segmented("Width", "segmented", widthChoices((w) => [w.label]), () => (compare() === "widths" ? "" : width()), pickWidth)),
      field("Design theme", segmented("Design theme", "segmented", () => Object.entries(themes).map(([value, label]) => ({ value, content: [label] })), theme, (value) => change({ theme: value }))),
      field("Compare", segmented("Compare", "segmented",
        () => [{ value: "", content: ["One"] }, ...Object.entries(compares).filter(([value]) => comparable(value)).map(([value, [title, short]]) => ({ value, title, content: [short] }))],
        compare, (value) => { change({ compare: value }); if (value) viewSheet.close(); }, () => String(comparable("options")))),
      el("button", { type: "button", class: "btn", onclick: copyReference }, icon("copy"), "Copy reference")));
  const sheets = [screenSheet, viewSheet];
  const closeSheets = () => sheets.filter((dialog) => dialog.open).forEach((dialog) => dialog.close());
  const open = (dialog) => { dialog.showModal(); dialog.querySelector("h2")?.focus(); };
  const screenName = el("span", {});
  const viewButton = el("button", { type: "button", class: "icon-btn", onclick: () => open(viewSheet) });
  updates.push(() => {
    screenName.textContent = compare() === "screens" ? "All screens" : screen().name;
    viewButton.replaceChildren(icon(compare() ? "layout-grid" : widths[width()].icon));
    viewButton.setAttribute("aria-label", `View: ${compare() ? compares[compare()][0] : widths[width()].label}, ${theme()}`);
  });
  const dock = el("div", { class: "design-dock" },
    el("button", { type: "button", class: "btn design-dock__screen", "aria-label": "Choose screen", onclick: () => open(screenSheet) }, screenName, icon("chevrons-up-down")),
    optionPicker((o) => [o.label]), viewButton);

  // The stage. Changing only width or theme keeps the running design.
  const set = el("div", { class: "design-set" });
  const stage = el("div", { class: "design-stage", tabindex: "-1" }, set);
  /** @type {{ item: Item, figure: HTMLElement, box: HTMLElement, frame: HTMLIFrameElement, name: HTMLElement, size: HTMLElement, zoom?: HTMLElement }[]} */
  let shown = [];
  let shownKey = "";

  /** @typedef {{ screen: number, option: number, width: string, name: string }} Item */
  /** @returns {Item[]} */
  function plan() {
    const { screen: s, option: o } = state;
    const w = width();
    switch (compare()) {
      case "widths": return Object.entries(widths).map(([key, value]) => ({ screen: s, option: o, width: key, name: value.label }));
      case "options": return options().map((value, i) => ({ screen: s, option: i, width: w, name: `${value.label}: ${value.name}` }));
      case "screens": return screens.map((value, i) => {
        const option = i === s ? o : 0;
        const label = value.options?.[option]?.label;
        return { screen: i, option, width: w, name: label ? `${value.name} ${label}` : value.name };
      });
      default: return [{ screen: s, option: o, width: w, name: widths[w].label }];
    }
  }

  function build(item, many) {
    const s = screens[item.screen];
    const query = new URLSearchParams({ screen: s.key });
    const option = s.options?.[item.option];
    if (option) query.set("option", option.key);
    const frame = el("iframe", {
      sandbox: "allow-scripts", referrerpolicy: "no-referrer", loading: many ? "lazy" : undefined, title: `${s.name}, ${item.name}`,
      allow: "camera 'none'; microphone 'none'; geolocation 'none'; clipboard-read 'none'; clipboard-write 'none'; payment 'none'; fullscreen 'none'",
      src: `/_/artifacts/${encodeURIComponent(id)}?${query}`,
    });
    const alone = () => {
      change({ screen: item.screen, option: item.option, width: item.width === device() ? state.width && item.width : item.width, compare: "" });
      stage.focus({ preventScroll: true });
    };
    const name = many ? el("button", { type: "button", title: "Open on its own", onclick: alone }, item.name) : el("b", {});
    const size = el("span", {});
    const zoom = many ? undefined : el("button", { type: "button", title: "Switch between fit and actual size", onclick: () => { state.actual = !state.actual; layout(); } });
    const box = el("div", { class: "design-frame__box" }, frame,
      // On a small screen a small running design would swallow taps and scrolling.
      many && mobile.matches ? el("button", { type: "button", class: "design-frame__open", "aria-label": `Open ${item.name}`, onclick: alone }) : undefined);
    const figure = el("figure", { class: "design-frame" }, el("figcaption", {}, name, size, zoom), box);
    return { item, figure, box, frame, name, size, zoom };
  }

  function dispose() {
    for (const { frame } of shown) frame.dispatchEvent(new Event("arto:artifact:dispose"));
    shown = [];
  }

  function layout() {
    const many = shown.length > 1;
    const native = mobile.matches && !many && width() === device();
    stage.classList.toggle("design-stage--native", native);
    set.classList.toggle("design-set--many", many);
    const style = getComputedStyle(stage);
    const px = (value) => Number.parseFloat(value) || 0;
    const room = stage.clientWidth - px(style.paddingLeft) - px(style.paddingRight);
    const height = Math.max(minStageHeight, stage.clientHeight - px(style.paddingTop) - px(style.paddingBottom) - captionHeight);
    const gap = px(getComputedStyle(set).columnGap);
    const columns = (n, w) => Math.min(1, (room - gap * (n - 1)) / (n * w));
    let shared = 1;
    if (many && !mobile.matches) {
      const total = shown.reduce((sum, { item }) => sum + widths[item.width].w, 0);
      shared = Math.min(1, (room - gap * (shown.length - 1)) / total);
      if (shared < minRowScale) shared = columns(Math.max(2, Math.ceil(shown.length / 2)), widths[shown[0].item.width].w);
    }
    for (const { item, figure, box, frame, name, size, zoom } of shown) {
      let { w, h } = widths[item.width];
      let scale = shared;
      if (native) {
        [w, h, scale] = [stage.clientWidth, stage.clientHeight, 1];
      } else if (!many) {
        scale = state.actual ? 1 : Math.min(1, room / w);
        h = state.actual ? height : Math.min(h, Math.round(height / scale));
        name.textContent = item.name;
      } else if (mobile.matches) {
        scale = columns(item.width === "desktop" ? 1 : 2, w);
      }
      // Rounding down keeps two half-width frames on one row.
      const shownWidth = `${Math.floor(w * scale)}px`;
      Object.assign(frame.style, { width: `${w}px`, height: `${h}px`, transform: `scale(${scale})`, colorScheme: theme() });
      Object.assign(box.style, { width: shownWidth, height: `${Math.floor(h * scale)}px` });
      figure.style.width = shownWidth;
      size.textContent = many ? `${w}px` : `${w} × ${h}`;
      if (zoom) {
        zoom.hidden = scale === 1 && !state.actual;
        zoom.textContent = state.actual ? "Fit" : `Fit ${Math.round(scale * 100)}%`;
      }
    }
  }

  function update() {
    const items = plan();
    const many = items.length > 1;
    const key = JSON.stringify([many && mobile.matches, items.map((item) => [item.screen, item.option, many && item.width])]);
    if (key !== shownKey) {
      shownKey = key;
      dispose();
      shown = items.map((item) => build(item, many));
      stage.scrollTo?.(0, 0);
      set.replaceChildren(...shown.map(({ figure }) => figure));
      for (const { frame } of shown) bindFrame(frame);
    } else {
      items.forEach((item, i) => { shown[i].item = item; });
    }
    for (const { frame } of shown) if (frame.dataset.scheme !== theme()) frame.dataset.scheme = theme();
    updates.forEach((run) => run());
    layout();
  }

  root.replaceChildren(bar, stage, dock, ...sheets, toast);
  update();
  const resized = new ResizeObserver(layout);
  resized.observe(stage);
  const themed = new MutationObserver(update);
  themed.observe(document.documentElement, { attributes: true, attributeFilter: ["data-scheme"] });
  let was = device();
  window.addEventListener("resize", () => {
    if (was === device()) return;
    was = device();
    closeSheets();
    update();
  }, { signal });

  return () => {
    controller.abort();
    resized.disconnect();
    themed.disconnect();
    clearTimeout(toastTimer);
    dispose();
    root.replaceChildren();
  };
}
