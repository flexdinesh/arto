import { beginMeasurement, measure } from "/reader-budget.js";

const reader = document.querySelector("[data-file-reader]");
const el = (name) => reader.querySelector(`[data-file-${name}]`);
const status = () => el("status").textContent;

function check(ok, message) {
  if (!ok) throw new Error(message);
}

async function waitFor(predicate, message) {
  const deadline = performance.now() + 5000;
  while (!predicate()) {
    check(performance.now() < deadline, message + " · " + status());
    await new Promise((resolve) => requestAnimationFrame(resolve));
  }
}

async function exercise() {
  await waitFor(() => !el("find").hidden, "Reader enhancement did not start");
  const metrics = [await measure("TXT first open", reader, null, { document: [1, 64 << 10], original: [0, 0], page: [0, 0] }, 180)];
  const source = el("rows").parentElement;
  const wrap = el("wrap");
  const find = el("find");
  const query = find.elements.namedItem("query");
  const search = (term) => {
    query.value = term;
    query.dispatchEvent(new Event("input"));
    find.requestSubmit();
  };

  check(el("rows").children.length === 3, "Initial source was not bounded");
  check(matchMedia("(pointer: coarse)").matches && matchMedia("(prefers-reduced-motion: reduce)").matches,
    "Chromium did not emulate the touch and reduced-motion settings");
  // Buttons are smaller than the area around them that takes the touch.
  check(parseFloat(getComputedStyle(find.closest("details").querySelector("summary"), "::after").height) >= 44 && wrap.closest("label").getBoundingClientRect().height >= 44,
    "Reader controls were too small for touch");
  check(el("rows").getAttribute("role") === "list" && el("status").getAttribute("aria-live") === "polite" &&
    el("rows").firstElementChild.getAttribute("role") === "listitem", "Source or status lost its accessible semantics");
  check(!reader.querySelector("sample"), "Source markup was executed as HTML");
  check(source.scrollWidth <= source.clientWidth + 1, "Wrapped source overflowed at 320px");
  wrap.click();
  check(source.scrollWidth > source.clientWidth + 1, "Unwrapped source did not scroll inside the reader");
  check(reader.scrollWidth <= reader.clientWidth + 1, "Long unwrapped source widened the reader");
  wrap.click();
  document.documentElement.style.fontSize = "200%";
  const overflow = [...reader.querySelectorAll("*")].filter((item) =>
    item.getBoundingClientRect().right > reader.getBoundingClientRect().right + 1
  ).map((item) => item.className || item.tagName);
  check(reader.scrollWidth <= reader.clientWidth + 1, "Reader overflowed at 200% text size: " + overflow.join(", "));
  document.documentElement.style.fontSize = "";
  document.documentElement.dataset.theme = "dark";
  check(getComputedStyle(document.documentElement).colorScheme === "dark", "Dark theme did not apply");
  const findMenu = find.closest("details");
  const moreMenu = wrap.closest("details");
  check(!findMenu.open && !moreMenu.open, "File tools did not start closed");
  moreMenu.querySelector("summary").click();
  await waitFor(() => moreMenu.open, "More did not open");
  check(reader.scrollWidth <= reader.clientWidth + 1, "The More menu widened the reader");
  findMenu.querySelector("summary").click();
  await waitFor(() => document.activeElement === query && !moreMenu.open, "Find did not take over with its field focused");
  const typed = new KeyboardEvent("keydown", { key: "p", bubbles: true, cancelable: true });
  query.dispatchEvent(typed);
  check(!typed.defaultPrevented && document.activeElement === query, "A letter typed in Find moved through the menu");
  check(query.matches(":focus-visible") && getComputedStyle(query).boxShadow !== "none", "Find did not show keyboard focus");

  let copied;
  Object.defineProperty(navigator, "clipboard", { value: {
    async write([item]) {
      const blob = await item.getType("text/plain");
      copied = new TextDecoder().decode(await blob.arrayBuffer());
    },
  } });
  const [first, second] = el("rows").querySelectorAll("[data-file-text]");
  getSelection().setBaseAndExtent(first.firstChild, 0, second.firstChild, second.textContent.length);
  el("copy-selection").click();
  await waitFor(() => status() === "Copied to clipboard.", "Selection copy did not finish");
  check(copied === "<sample> needle\r\n  tabs\tand spaces", "Selection copy lost exact CRLF or included line numbers");
  el("copy-all").click();
  check(!el("copy-download").hidden && /1 MiB/.test(status()), "Copy limit did not offer the download");

  const sourceSize = Number(reader.dataset.size);
  const beforeSearch = await beginMeasurement();
  search("needle");
  await waitFor(() => status().includes("Match 1 of 2"), "Whole-file find missed the final line");
  metrics.push(await measure("TXT find", reader, beforeSearch, { original: [Math.ceil(sourceSize / (256 << 10)), sourceSize], page: [1, 32 << 10] }, 180));
  check(el("rows").querySelector("[data-file-text]").textContent === "<sample> needle",
    "Find dropped the matching line prefix");
  el("find-next").click();
  await waitFor(() => status().includes("Line 4"), "Next match did not open the final line");
  check(el("rows").querySelector("mark")?.textContent === "NEEDLE", "Final source match was not highlighted");
  check(el("rows").querySelector("[data-file-number]").textContent === "4", "Final match lost its original line number");
  el("find-prev").click();
  await waitFor(() => status().includes("Match 1 of 2"), "Previous match did not reopen the first match");

  const jump = el("jump");
  const beforeJump = await beginMeasurement();
  jump.elements.namedItem("line").value = "4";
  jump.requestSubmit();
  await waitFor(() => status() === "Line 4", "Line jump did not open the final line");
  metrics.push(await measure("TXT jump", reader, beforeJump, { original: [0, 0], page: [1, 32 << 10] }, 180));
  check(el("page-next").hidden && !el("page-prev").hidden, "Final page controls have the wrong direction");
  const previous = new URL(el("page-prev").href);
  check(previous.searchParams.get("file_version") === "2" && previous.searchParams.get("offset") === "0",
    "Server paging link did not retain the file version and byte offset");
  const fallback = new DOMParser().parseFromString(await (await fetch("/?file_version=2&offset=" + el("rows").firstElementChild.dataset.offset)).text(), "text/html");
  check(fallback.querySelector("[data-file-rows] > [data-line='4']") !== null, "Server paging requires JavaScript");
  el("page-prev").click();
  await waitFor(() => status() === "Lines 1–3", "Previous page did not restore the first source");
  el("page-next").scrollIntoView();
  el("page-next").click();
  await waitFor(() => status() === "Line 4", "Next page did not open the final line");
  check(document.activeElement === source && source.getBoundingClientRect().top < innerHeight,
    "Paging did not bring the new source into view");

  const beforeDownload = await beginMeasurement();
  const download = await fetch(reader.dataset.download);
  check(download.ok && download.headers.get("Content-Disposition").startsWith("attachment"), "Download lost its attachment response");
  const downloaded = await download.arrayBuffer();
  check(downloaded.byteLength === sourceSize, "Original download did not have the recorded byte count");
  metrics.push(await measure("TXT download", reader, beforeDownload, { original: [1, sourceSize], page: [0, 0] }, 180));

  await fetch("/hold", { method: "POST" });
  search("unmatched");
  const signal = AbortSignal.timeout(5000);
  await fetch("/started", { signal });
  el("cancel").click();
  await fetch("/stopped", { signal });
  check(status() === "Canceled." && el("progress").hidden, "Cancel did not clear progress");

  await fetch("/retry", { method: "POST" });
  search("needle");
  await waitFor(() => status().includes("Match 1 of 2"), "A new search after cancellation did not recover");

  await fetch("/revoke", { method: "POST" });
  search("revoked");
  await waitFor(() => status() === "This file is unavailable.", "Access loss did not surface");
  check(!el("rows").children.length && el("controls").hidden,
    "Access loss left source text or its tools visible");
  return metrics.join("\n");
}

try {
  const metrics = await exercise();
  await fetch("/result", {
    method: "POST", body: JSON.stringify({
      passed: true,
      detail: "TXT reflow, focus, access loss, cancellation and retry\n" + metrics,
    }),
  });
} catch (error) {
  await fetch("/result", { method: "POST", body: JSON.stringify({ passed: false, detail: String(error) }) });
}
