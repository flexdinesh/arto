const assert = (condition, message) => { if (!condition) throw new Error(message); };
const frame = () => new Promise((resolve) => requestAnimationFrame(() => setTimeout(resolve)));
const send = (passed, detail) => fetch("/result", { method: "POST", body: JSON.stringify({ passed, detail }) });
const key = async (value) => {
  document.activeElement.dispatchEvent(new KeyboardEvent("keydown", { key: value, bubbles: true, cancelable: true }));
  await frame();
};

try {
  const form = document.querySelector("form");
  const menu = form.querySelector("details");
  const toggle = menu.querySelector("summary");
  const team = () => new FormData(form).get("team");
  assert(!menu.hidden && toggle.textContent.trim() === "Team b", "the menu did not show the selected option");

  document.querySelector("label[for=team]").click();
  document.getElementById("team").focus();
  assert(document.activeElement === toggle, "the label's field did not hand focus to the menu");
  await key("ArrowDown");
  assert(menu.open && toggle.getAttribute("aria-expanded") === "true", "ArrowDown did not open the menu");

  const filter = menu.querySelector("[data-menu-filter] input");
  filter.focus();
  filter.value = "team d";
  filter.dispatchEvent(new Event("input", { bubbles: true }));
  await key("ArrowDown");
  assert(document.activeElement.dataset.value === "d", "the filter did not narrow the choices");
  document.activeElement.click();
  await frame();
  assert(team() === "d" && !menu.open && document.activeElement === toggle, "a choice did not set the form's value and close");

  await key("ArrowDown");
  await key("Escape");
  assert(!menu.open && team() === "d", "Escape changed the value or left the menu open");
  form.reset();
  await frame();
  assert(team() === "b" && toggle.textContent.trim() === "Team b", "reset did not restore the shown option");
  await send(true, "");
} catch (error) {
  await send(false, String(error?.stack ?? error));
}
