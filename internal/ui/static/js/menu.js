// arto menus: every <details data-menu> (ui-picker, ui-combobox, the team
// switcher, a file's contents). They open and follow their links without
// JavaScript; this adds:
//
// - One open at a time; Escape, an outside click or [data-menu-close] closes.
// - Up, Down, Home and End move through the choices, and typing a letter
//   jumps to the next choice that starts with it. Opening from the keyboard
//   lands on the current choice.
// - A filter field over long lists (ui-menu-filter).
// - [data-menu-focus] is the field a menu of controls opens on, and sending
//   its form closes the menu with [data-menu-submit].
// - A menu that would run past the bottom of the window opens upwards.
//
// Everything is delegated, so menus added later need no setup beyond
// readyMenus for their filter fields.

const CHOICE = "a[href], button:not(:disabled), input[type=checkbox]";

/** @param {Element} menu */
const choices = (menu) =>
  [...menu.querySelectorAll(`:scope > :not(summary) :is(${CHOICE})`)].filter(
    (el) => el instanceof HTMLElement && !el.closest("[hidden]") && el.getClientRects().length > 0,
  );

const isCurrent = (el) =>
  el.matches('[aria-current], [aria-selected="true"]') || (el instanceof HTMLInputElement && el.checked);

/** @param {Element} el */
const textOf = (el) => (el instanceof HTMLInputElement ? el.closest("label") ?? el : el).textContent.trim().toLowerCase();

const openMenus = () => [...document.querySelectorAll("details[data-menu][open]")];

/** Closes a menu without losing the focus inside it. */
const closeToToggle = (menu) => {
  if (menu.contains(document.activeElement)) menu.querySelector("summary")?.focus({ preventScroll: true });
  menu.open = false;
};

/** @param {Element | null} except */
const closeMenus = (except) => {
  for (const menu of openMenus()) if (menu !== except && !menu.contains(except)) menu.open = false;
};

export function readyMenus(root) {
  for (const filter of root.querySelectorAll("[data-menu-filter][hidden]")) filter.hidden = false;
  for (const button of root.querySelectorAll("[data-menu-close][hidden]")) button.hidden = false;
}
readyMenus(document);

/** @param {HTMLInputElement} input */
export function filterMenu(input) {
  const q = input.value.trim().toLowerCase();
  const list = input.closest("[data-menu]")?.querySelectorAll(".pick__option") ?? [];
  for (const option of list) option.hidden = !(option.querySelector(".pick__label")?.textContent ?? "").toLowerCase().includes(q);
}

let byKeyboard = false;
document.addEventListener("pointerdown", () => { byKeyboard = false; }, true);
document.addEventListener("keydown", () => { byKeyboard = true; }, true);

// toggle does not bubble, so listen on the way down.
document.addEventListener("toggle", (event) => {
  const menu = event.target;
  if (!(menu instanceof HTMLDetailsElement) || !menu.matches("[data-menu]")) return;
  if (!menu.open) {
    const filter = menu.querySelector("[data-menu-filter] input");
    if (filter instanceof HTMLInputElement && filter.value) {
      filter.value = "";
      filterMenu(filter);
    }
    return;
  }
  closeMenus(menu);
  const panel = menu.querySelector(".pick__panel");
  if (panel) {
    menu.classList.remove("pick--up");
    const box = panel.getBoundingClientRect();
    const top = menu.getBoundingClientRect().top;
    if (getComputedStyle(panel).position === "absolute" && box.bottom > window.innerHeight && top > box.height) menu.classList.add("pick--up");
  }
  // A long list opens on the choice in use, not at its start.
  const current = choices(menu).find(isCurrent);
  const scroller = current?.closest(".pick__list");
  if (current && scroller) {
    const row = current.getBoundingClientRect(), box = scroller.getBoundingClientRect();
    scroller.scrollTop += row.top - box.top - (box.height - row.height) / 2;
  }
  const field = menu.querySelector("[data-menu-focus]");
  if (field instanceof HTMLInputElement) {
    field.focus();
    field.select();
    return;
  }
  if (menu.dataset.restoring !== undefined || menu.contains(document.activeElement) && document.activeElement?.tagName !== "SUMMARY") return;
  const filter = menu.querySelector("[data-menu-filter]:not([hidden]) input");
  if (filter instanceof HTMLElement && matchMedia("(pointer: fine)").matches) filter.focus();
  else if (byKeyboard) {
    const list = choices(menu);
    (list.find(isCurrent) ?? list[0])?.focus();
  }
}, true);

document.addEventListener("click", (event) => {
  const target = event.target instanceof Element ? event.target : null;
  if (target?.closest("[data-menu-close]")) {
    const menu = target.closest("details[data-menu]");
    if (menu) closeToToggle(menu);
    closeMenus(null);
  }
  else closeMenus(target?.closest("details[data-menu]") ?? null);
});

// Before the form's own handler, which may move the focus on.
document.addEventListener("submit", (event) => {
  const menu = event.target instanceof Element && event.target.matches("[data-menu-submit]") && event.target.closest("details[data-menu]");
  if (menu) closeToToggle(menu);
}, true);

document.addEventListener("input", (event) => {
  if (event.target instanceof HTMLInputElement && event.target.closest("[data-menu-filter]")) filterMenu(event.target);
});

document.addEventListener("keydown", (event) => {
  if (event.metaKey || event.ctrlKey || event.altKey || event.defaultPrevented || event.isComposing) return;
  const target = event.target instanceof Element ? event.target : null;
  const menu = target?.closest("details[data-menu]") ?? openMenus().at(-1);
  if (!(menu instanceof HTMLDetailsElement)) return;
  const onToggle = target?.parentElement === menu && target.tagName === "SUMMARY";
  if (event.key === "Escape") {
    if (!menu.open) return;
    event.preventDefault();
    menu.open = false;
    menu.querySelector("summary")?.focus();
    return;
  }
  if (!menu.contains(target)) return;
  if (!menu.open) {
    if (onToggle && (event.key === "ArrowDown" || event.key === "ArrowUp")) {
      event.preventDefault();
      menu.open = true;
    }
    return;
  }
  const inFilter = Boolean(target?.closest("[data-menu-filter]"));
  // Text and number fields keep their own keys.
  if (!inFilter && target instanceof HTMLInputElement && target.type !== "checkbox" && target.type !== "radio") return;
  const list = choices(menu);
  if (!list.length) return;
  const at = list.indexOf(target);
  let next;
  if (event.key === "ArrowDown") next = list[(at + 1) % list.length];
  else if (event.key === "ArrowUp") next = list[at > 0 ? at - 1 : list.length - 1];
  else if (event.key === "Enter" && inFilter) {
    event.preventDefault();
    list[0].click();
    return;
  } else if (inFilter) return;
  else if (event.key === "Home") next = list[0];
  else if (event.key === "End") next = list.at(-1);
  else if (event.key === "Enter" && target instanceof HTMLInputElement) {
    event.preventDefault();
    target.click();
    return;
  } else if (event.key.length === 1 && event.key !== " ") {
    const rest = [...list.slice(at + 1), ...list.slice(0, at + 1)];
    next = rest.find((el) => textOf(el).startsWith(event.key.toLowerCase()));
  }
  if (next instanceof HTMLElement) {
    event.preventDefault();
    next.focus();
    next.closest(".pick__option")?.scrollIntoView({ block: "nearest" });
  }
});
