const reader = document.querySelector("[data-file-reader]");
const file = (name) => reader.querySelector(`[data-file-${name}]`);
const log = (name) => reader.querySelector(`[data-log-${name}]`);
const status = () => file("status").textContent;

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

async function exercise() {
  await waitFor(() => !log("filters").hidden, "Log enhancement did not start");
  check(file("rows").children.length === 3 && !reader.querySelector("img[src=bad]"), "Inert first paint");
  check(log("line").getBoundingClientRect().height >= 44 &&
    matchMedia("(prefers-reduced-motion: reduce)").matches, "Touch or motion settings");
  const filters = log("filters");
  filters.closest("details").open = true;
  log("copy").closest("details").open = true;
  document.documentElement.style.fontSize = "200%";
  check(reader.scrollWidth <= reader.clientWidth + 1, "Narrow zoom layout overflowed");
  document.documentElement.style.fontSize = "";
  document.querySelector("main").style.width = "100%";
  document.documentElement.dataset.theme = "dark";
  check(getComputedStyle(document.documentElement).colorScheme === "dark", "Dark theme");
  log("line").focus();
  check(log("line").matches(":focus-visible") && log("line").getAttribute("aria-label") === "Select line 1" &&
    file("status").getAttribute("aria-live") === "polite", "Keyboard focus or accessible labels");

  for (const input of filters.querySelectorAll("input")) input.checked = input.value === "5";
  filters.requestSubmit();
  await waitFor(() => status().includes("of 2 lines"), "Whole log filter");
  check([...file("rows").children].map((row) => row.dataset.line).join(",") === "1,19", "Filter reordered lines");
  check(file("rows").textContent.includes("⟦U+202E⟧"), "Dynamic rows must escape bidi controls");
  log("context").click();
  await waitFor(() => status().includes("Context lines 1–6"), "First context");
  check(log("hit").dataset.line === "1" && file("rows").children.length === 6, "First context lost surrounding lines");
  log("return").click();
  await waitFor(() => status().includes("of 2 lines"), "Return to filtered results");

  const find = file("find");
  const query = find.elements.namedItem("query");
  const search = (term) => {
    query.value = term;
    query.dispatchEvent(new Event("input"));
    find.requestSubmit();
  };
  search("needle");
  await waitFor(() => status().includes("Match 1 of 2"), "Filtered literal search");
  file("find-next").click();
  await waitFor(() => status().includes("Match 2 of 2 · Line 19"), "Next match missed EOF");
  log("context").click();
  await waitFor(() => status().includes("Context lines 14–19"), "Last context");
  check(log("hit").dataset.line === "19" && document.activeElement.closest("[data-line]") === log("hit"), "Context focus");
  log("expand").click();
  await waitFor(() => status().includes("Context lines 9–19"), "Expand context");
  log("return").click();
  await waitFor(() => status().includes("Match 2 of 2"), "Return to exact match");
  search("not present");
  await waitFor(() => status().includes("No matches at the selected levels"), "Failed search empty state");
  await fetch("/failure/503", { method: "POST" });
  search("needle");
  await waitFor(() => status().includes("Try Find again"), "Failed search retry state");
  check(!file("rows").parentElement.hidden, "Transient failure hid readable source");
  await fetch("/failure/0", { method: "POST" });

  let copied;
  Object.defineProperty(navigator, "clipboard", { value: {
    async write([item]) {
      const blob = await item.getType("text/plain");
      copied = await blob.text();
    },
  } });
  const copy = log("copy");
  copy.elements.namedItem("first").value = "1";
  copy.elements.namedItem("last").value = "2";
  copy.requestSubmit();
  await waitFor(() => status() === "Copied to clipboard.", "Copy range");
  check(copied === "ERROR <img src=bad> Needle\r\nINFO needle\r\n", "Copy changed source");
  file("end").click();
  await waitFor(() => status() === "Line 19", "Jump to end");
  log("reset").click();
  await waitFor(() => status().startsWith("Lines 1–") && query.value === "", "Reset to beginning");
  check([...filters.querySelectorAll("input")].every((input) => input.checked), "Reset hid Unknown");

  await fetch("/failure/409", { method: "POST" });
  search("needle");
  await waitFor(() => !file("reload").hidden, "Stale revision reload");
  check(file("rows").children.length === 0 && filters.hidden && query.value === "", "Stale revision retained state");
}

try {
  await exercise();
  await fetch("/result", { method: "POST", body: JSON.stringify({ passed: true }) });
} catch (error) {
  await fetch("/result", { method: "POST", body: JSON.stringify({ detail: error.message }) });
}
