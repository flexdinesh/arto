// The dismiss button of a notice Go puts in a React document (admin).
// Without JavaScript it stays hidden.
document.addEventListener("click", (event) => {
  const button = event.target instanceof Element ? event.target.closest("[data-flash-dismiss]") : null;
  const flash = button?.closest(".flash");
  if (!(flash instanceof HTMLElement)) return;
  flash.classList.add("is-leaving");
  window.setTimeout(() => flash.remove(), 200);
});
for (const button of document.querySelectorAll("[data-flash-dismiss]")) {
  if (button instanceof HTMLElement) button.hidden = false;
}
