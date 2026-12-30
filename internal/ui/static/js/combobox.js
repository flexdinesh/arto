// arto combobox (ui-combobox): shows the menu in place of its native select.
// The select keeps the name, value, validation and change events, so forms
// and scripts read it as before. menu.js moves through the choices.

for (const root of document.querySelectorAll("[data-combobox]")) {
  const select = root.querySelector("select");
  const menu = root.querySelector("details");
  const toggle = menu?.querySelector("summary");
  const shown = root.querySelector("[data-combobox-value]");
  if (!select || !menu || !toggle || !shown) continue;
  const options = [...menu.querySelectorAll("[data-value]")];

  const sync = () => {
    const current = options.find((option) => option.dataset.value === select.value);
    shown.replaceChildren();
    const icon = current?.querySelector(".icon:not(.pick__check)");
    if (icon) shown.append(icon.cloneNode(true));
    shown.append(current?.querySelector(".pick__label")?.textContent ?? "");
    for (const option of options) option.setAttribute("aria-selected", String(option === current));
    const invalid = select.getAttribute("aria-invalid");
    if (invalid) toggle.setAttribute("aria-invalid", invalid);
    toggle.toggleAttribute("aria-disabled", select.disabled);
  };

  const described = select.getAttribute("aria-describedby");
  if (described) toggle.setAttribute("aria-describedby", described);
  toggle.setAttribute("aria-expanded", "false");
  menu.addEventListener("toggle", () => toggle.setAttribute("aria-expanded", String(menu.open)));
  menu.addEventListener("click", (event) => {
    const option = event.target instanceof Element ? event.target.closest("[data-value]") : null;
    if (!(option instanceof HTMLElement)) return;
    const changed = select.value !== option.dataset.value;
    select.value = option.dataset.value ?? "";
    sync();
    menu.open = false;
    toggle.focus();
    if (changed) select.dispatchEvent(new Event("change", { bubbles: true }));
  });
  select.addEventListener("change", sync);
  select.form?.addEventListener("reset", () => window.setTimeout(sync));
  // The label, validation and "first invalid field" focus land on the select.
  select.addEventListener("focus", () => toggle.focus());
  select.tabIndex = -1;
  select.classList.add("combo__native");
  sync();
  menu.hidden = false;
}
