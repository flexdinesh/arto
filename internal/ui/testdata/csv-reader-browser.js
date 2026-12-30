import { beginMeasurement, measure } from "/reader-budget.js";

const sheet = document.querySelector("#file-sheet");
const get = (selector, root = sheet) => root.querySelector(selector);
const action = (name, root) => get(`[data-csv-action="${name}"]`, root);
const button = (label, root = sheet) => [...root.querySelectorAll("button")].find((node) => node.textContent === label);
const inspect = (record, column) => get(`[data-csv-cell][data-record="${record}"][data-column="${column}"]`);
const row = () => get("tbody th")?.textContent;
const clipboard = () => navigator.clipboard.readText();
// A 32 × 12 window needs a td, button and text span for each short cell.
// The remaining nodes cover row/column labels, inspector and page controls.
const sheetNodes = 1500;

function assert(condition, message) {
  if (!condition) throw new Error(message);
}
async function waitFor(predicate, label) {
  const end = performance.now() + 6000;
  while (!(await predicate())) {
    if (performance.now() >= end) throw new Error(`${label} · ${get("[data-csv-status]").textContent}`);
    await new Promise((resolve) => setTimeout(resolve, 20));
  }
}
function submit(selector, values, root = sheet) {
  const form = get(selector, root);
  form.closest("details")?.setAttribute("open", "");
  for (const [name, value] of Object.entries(values)) form.elements.namedItem(name).value = value;
  form.requestSubmit();
}
function hit(node, key, options = {}) {
  node.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true, ...options }));
}

try {
  await waitFor(async () => (await navigator.permissions.query({ name: "clipboard-read" })).state === "granted",
    "clipboard reading permission");
  const originalClipboard = await clipboard();
  await waitFor(() => get("table").getAttribute("role") === "grid", "grid enhancement");
  const metrics = [await measure("CSV first open", sheet, null, { document: [1, 128 << 10], original: [0, 0] }, 1200)];
  assert(get("th").textContent === "Record", "original record number header");
  assert(window.matchMedia("(pointer: coarse)").matches, "touch media");
  assert(window.matchMedia("(prefers-reduced-motion: reduce)").matches, "reduced motion media");
  const viewport = get("[data-csv-viewport]");
  assert(viewport.scrollWidth > viewport.clientWidth, "sheet scrolls sideways");
  assert(document.documentElement.scrollWidth <= window.innerWidth, "sheet must not make the document overflow");
  const pin = get("thead th");
  const left = pin.getBoundingClientRect().left;
  viewport.scrollLeft = 80;
  assert(Math.abs(pin.getBoundingClientRect().left - left) < 2, "record numbers are pinned horizontally");
  document.documentElement.dataset.theme = "dark";
  assert(getComputedStyle(document.documentElement).colorScheme === "dark", "dark theme");
  document.documentElement.dataset.theme = "light";

  submit("[data-csv-find]", { query: "late-finder" });
  action("cancel").click();
  await waitFor(() => get("[data-csv-status]").textContent === "Operation cancelled.", "cancel indexing");
  assert(row() === "2", "cancel keeps the server-rendered sheet");
  inspect(2, 12).click();
  assert(get(".csv-file__inspected")?.textContent === "preview", "cold inspection uses the rendered cell immediately");
  action("extend").click();
  const beforePage = await beginMeasurement();
  get('[data-csv-step="next-rows"]').click();
  await waitFor(() => inspect(34, 12), "touch paging from a cold sheet");
  const sourceSize = Number(sheet.dataset.size);
  metrics.push(await measure("CSV cold page", sheet, beforePage, { original: [Math.ceil(sourceSize / (256 << 10)) + 2, sourceSize] }, sheetNodes));
  button("Next columns").click();
  await waitFor(() => inspect(34, 13), "touch paging across both windows");
  inspect(34, 13).click();
  assert(get("[data-csv-selection]").textContent === "66 cells selected", "touch paging preserved the original anchor");
  assert(get('td[aria-selected="true"]') && getComputedStyle(get('td[aria-selected="true"]')).boxShadow !== "none",
    "range has a visible selection edge");
  assert(get("[data-csv-selection]").getAttribute("role") === "status", "range size is announced");
  button("Previous columns").click();
  await waitFor(() => inspect(34, 3), "return to first column window");

  submit("[data-csv-find]", { query: "late-finder" });
  await waitFor(() => get("[data-csv-count]").textContent.startsWith("1 of 49"), "full-file find");
  assert(row() === "50", "late match lost its original record number");
  button("Next columns").click();
  await waitFor(() => inspect(50, 13), "next columns");
  assert(inspect(50, 13).textContent === "late-finder", "late match across columns");
  button("Previous columns").click();
  await waitFor(() => inspect(50, 3), "previous columns");
  inspect(50, 3).click();
  await waitFor(() => button("Continue cell"), "long cell inspector");
  assert(!get(".csv-file__inspected").textContent.includes("end-of-cell"), "inspector must bound the preview");
  button("Continue cell").click();
  await waitFor(() => get("[data-csv-inspector]").textContent.includes("Continued value"), "cell continuation");
  action("copy").click();
  await waitFor(() => get("[data-csv-status]").textContent.includes("1 MiB clipboard limit"), "large clipboard limit");
  assert((await clipboard()) === originalClipboard, "over-limit copy changed the clipboard");

  action("clear").click();
  await waitFor(() => row() === "2", "clear find");
  submit("[data-csv-filter]", { column: "B", query: "east" });
  await waitFor(() => get("[data-csv-count]").textContent.startsWith("2 of 49"), "column filter");
  submit("[data-csv-filter]", { column: "D", query: "late-only" });
  await waitFor(() => get("[data-csv-count]").textContent.startsWith("1 of 49"), "AND of filters");
  assert(row() === "49", "filter values changed source record numbering");
  action("clear").click();
  await waitFor(() => row() === "2", "clear filters");
  const beforeSort = await beginMeasurement();
  submit("[data-csv-sort]", { column: "A", mode: "numeric", direction: "asc" });
  await waitFor(() => row() === "3", "numeric sort");
  metrics.push(await measure("CSV sort", sheet, beforeSort, { original: [1, 0] }, sheetNodes));
  assert(sheet.querySelectorAll("tbody tr").length <= 32 && sheet.querySelectorAll("thead th").length <= 13,
    "sort grew the row or column window");
  assert(get("tbody tr:nth-child(2) th").textContent === "4", "numeric ties use source order");
  assert(inspect(3, 1).textContent === "0002", "numeric sort preserves leading zeroes");
  assert(get("th[aria-sort=ascending]").dataset.column === "1", "sort is announced");
  action("clear").click();
  await waitFor(() => row() === "2", "clear sort");

  const bottom = inspect(33, 12);
  bottom.focus();
  hit(bottom, "ArrowDown", { shiftKey: true });
  await waitFor(() => document.activeElement === inspect(34, 12), "keyboard selection across rows");
  hit(document.activeElement, "ArrowRight", { shiftKey: true });
  await waitFor(() => document.activeElement === inspect(34, 13), "keyboard selection across columns");
  assert(get("[data-csv-selection]").textContent === "4 cells selected", "selection rectangle crosses windows");
  action("copy").click();
  await waitFor(async () => (await clipboard()) === "L31\tM31\nL32\tM32", "copy traverses both windows");

  button("Previous rows").click();
  await waitFor(() => inspect(2, 13), "return to original rows");
  button("Previous columns").click();
  await waitFor(() => inspect(2, 3), "return to original columns");
  inspect(2, 3).click();
  await waitFor(() => get(".csv-file__inspected")?.textContent.includes("quoted"), "formula cell inspector");
  const before = await clipboard();
  action("copy").click();
  await waitFor(() => get("dialog").open, "formula confirmation");
  assert((await clipboard()) === before, "formula copied before confirmation");
  get("dialog button[value=cancel]").click();
  await waitFor(() => !get("dialog").open, "cancel formula confirmation");
  assert((await clipboard()) === before, "cancelled formula copy wrote the clipboard");
  action("copy").click();
  await waitFor(() => get("dialog").open, "formula confirmation after cancel");
  get("dialog button[value=copy]").click();
  await waitFor(async () => (await clipboard()).includes("=123\tquoted"), "confirmed formula copy");
  const copied = await clipboard();
  assert(copied.startsWith('"') && copied.endsWith('"'), "TSV quotes tabs and newlines");

  get("[data-csv-header]").click();
  await waitFor(() => row() === "1", "temporary no-header view");
  assert(get("[data-csv-count]").textContent.startsWith("50 of 50"), "header becomes a data row");
  await fetch("/failure/409", { method: "POST" });
  submit("[data-csv-find]", { query: "ready" });
  await waitFor(() => !get("[data-csv-reload]").hidden, "stale revision recovery");
  assert(!get("[data-csv-protected]").textContent.trim(), "stale content was retained");

  const unavailable = document.querySelector("#file-unavailable");
  await fetch("/failure/0", { method: "POST" });
  get("tbody [data-csv-cell]", unavailable).click();
  action("extend", unavailable).click();
  get("[data-csv-step=continue]", unavailable).click();
  await waitFor(() => get("tbody [data-csv-cell]", unavailable).textContent === "0010", "expand server window for selection");
  get("tbody [data-position=\"1\"][data-column=\"1\"]", unavailable).click();
  assert(get("[data-csv-selection]", unavailable).textContent === "2 cells selected", "continued sheet preserved the touch anchor");
  await fetch("/failure/404", { method: "POST" });
  submit("[data-csv-find]", { query: "ready" }, unavailable);
  await waitFor(() => get("[data-csv-status]", unavailable).textContent === "This file is no longer available.", "lost access");
  assert(!get("[data-csv-protected]", unavailable).textContent.trim(), "protected cells remained after access loss");

  await fetch("/result", { method: "POST", body: JSON.stringify({ passed: true, detail: metrics.join("\n") }) });
} catch (error) {
  await fetch("/result", { method: "POST", body: JSON.stringify({ passed: false, detail: error.stack }) });
}
