const reader = document.querySelector("[data-json-reader]");
const json = (name) => reader.querySelector(`[data-json-${name}]`);
const action = (name) => json(`action="${name}"`);
const status = () => json("status").textContent;
const rows = () => [...json("tree").querySelectorAll('[role="treeitem"]')];

function check(ok, detail) {
  if (!ok) throw new Error(detail + " · " + status());
}

async function waitFor(predicate, detail) {
  const deadline = performance.now() + 5000;
  while (!predicate()) {
    check(performance.now() < deadline, detail);
    await new Promise((resolve) => requestAnimationFrame(resolve));
  }
}

// The source viewer's reader: the text as stored, formatted or minified.
async function exerciseSource() {
  const source = document.querySelector("#source");
  const json = (name) => source.querySelector(`[data-json-${name}]`);
  const action = (name) => json(`action="${name}"`);
  const view = (name) => json(`view="${name}"`);
  const status = () => json("status").textContent;
  view("formatted").click();
  await waitFor(() => status() === "This token continues on the next page.", "Formatted token continuation");
  check(json("text").textContent.startsWith('{\n  "size": 9007199254740993,'), "Formatted indentation or token fidelity");
  view("minified").click();
  await waitFor(() => status() === "This token continues on the next page.", "Minified token continuation");
  check(json("text").textContent.startsWith('{"size":9007199254740993,"data":['), "Minification altered a token");
  action("next-page").click();
  await waitFor(() => !action("previous-page").disabled, "Transform continuation did not load");
  check(json("text").textContent.startsWith("aaaa"), "Continuation omitted a huge token");
  action("previous-page").click();
  await waitFor(() => json("text").textContent.startsWith("{"), "Transform previous page");
}

async function exercise() {
  await waitFor(() => rows().length === 7, "JSON did not open expanded");
  const [root, integer, array] = rows();
  check(root.getAttribute("aria-expanded") === "true" && array.getAttribute("aria-expanded") === "true",
    "A small file should open expanded");
  check(integer.textContent === '"size": 9007199254740993,', "Integer lost exact digits or JSON punctuation");
  check(rows().at(-1).textContent === '"__proto__": "<img src=bad>"', "Object name or last value changed");
  check(root.getBoundingClientRect().height >= 32 && matchMedia("(prefers-reduced-motion: reduce)").matches,
    "Touch dimensions or reduced motion");
  document.documentElement.style.fontSize = "200%";
  check(reader.scrollWidth <= reader.clientWidth + 1, "Narrow zoom layout overflowed");
  document.documentElement.style.fontSize = "";
  document.documentElement.dataset.theme = "dark";
  check(getComputedStyle(document.documentElement).colorScheme === "dark", "Dark theme");

  root.focus();
  const key = (name) => document.activeElement.dispatchEvent(new KeyboardEvent("keydown", { key: name, bubbles: true }));
  key("End");
  check(document.activeElement === rows().at(-1) && document.activeElement.matches(":focus-visible"),
    "Roving focus at the last item");
  key("ArrowLeft");
  key("ArrowLeft");
  check(document.activeElement.textContent === "{…}2 keys",
    "Keyboard fold did not show the count");
  key("ArrowRight");
  check(rows().length === 7, "Keyboard unfold lost loaded children");
  check(rows().some((row) => row.querySelector(".json-line__continues")), "Huge token has no continuation");
  check(!reader.querySelector("img"), "File content was interpreted as HTML");
  action("fold-all").click();
  check(rows().length === 3 && rows()[2].textContent === '"data": […]2 items', "Collapse all");

  const find = json("find");
  const query = find.elements.namedItem("query");
  const search = (term) => {
    query.value = term;
    query.dispatchEvent(new Event("input"));
    find.requestSubmit();
  };
  search("~late/key");
  action("cancel").click();
  check(status() === "Canceled." && json("progress").hidden, "Cancel did not stop the worker");
  search("~late/key");
  await waitFor(() => status().includes("Match 1 of 1"), "Late nested find");
  check(document.activeElement.getAttribute("aria-current") === "true" &&
    document.activeElement.textContent.includes("false"), "Search did not reveal and select a collapsed value");

  let copied;
  Object.defineProperty(navigator, "clipboard", { value: {
    async write([item]) {
      const blob = await item.getType("text/plain");
      copied = await blob.text();
    },
  } });
  action("copy-pointer").click();
  await waitFor(() => copied === "/data/1/~0late~1key", "Pointer copy");
  action("copy-value").click();
  await waitFor(() => copied === "false", "Exact selected scalar copy");

  if (action("fold-all").title === "Collapse all") action("fold-all").click();
  check(rows().length === 3, "Collapse all retained descendants");
  action("fold-all").click();
  check(rows().length === 7, "Expand all did not reopen loaded branches");

  await exerciseSource();

  search("absent");
  await waitFor(() => status().startsWith("No matches"), "Find empty state");
  await fetch("/failure/503", { method: "POST" });
  search("late");
  await waitFor(() => !action("retry").hidden, "Transient failure did not offer retry");
  await fetch("/failure/0", { method: "POST" });
  action("retry").click();
  await waitFor(() => status().includes("Match 1 of 1"), "Retry did not resume the query");
  const secondReader = reader.cloneNode(true);
  document.querySelector("main").append(secondReader);
  const { enhanceJSONReader } = await import(reader.querySelector('script[type="module"]').src);
  enhanceJSONReader(secondReader);
  await waitFor(() => secondReader.querySelectorAll('[role="treeitem"]').length === 7, "Second reader did not open");
  await fetch("/failure/409", { method: "POST" });
  search("late");
  await waitFor(() => !json("reload").hidden, "Version mismatch did not show reload");
  check(!reader.querySelector("[data-json-tree]") && query.value === "" && document.activeElement === json("reload"),
    "Stale reader retained content or left focus behind");

  await fetch("/failure/404", { method: "POST" });
  const secondFind = secondReader.querySelector("[data-json-find]");
  secondFind.elements.namedItem("query").value = "late";
  secondFind.requestSubmit();
  const secondStatus = secondReader.querySelector("[data-json-status]");
  await waitFor(() => secondStatus.textContent === "This file is unavailable.", "Revoked read did not clear the view");
  check(!secondReader.querySelector("[data-json-tree]") &&
    secondReader.querySelector("[data-json-reload]").hidden, "Revoked reader retained source or stale action");
}

try {
  await exercise();
  await fetch("/result", { method: "POST", body: JSON.stringify({ passed: true }) });
} catch (error) {
  await fetch("/result", { method: "POST", body: JSON.stringify({ detail: error.message }) });
}
