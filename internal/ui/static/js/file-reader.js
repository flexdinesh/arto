import "./menu.js";

const copyLimit = 1024 * 1024;
const rowBytes = 4096; // Maximum source bytes in one reader row.
const filterPageLines = 12;
const contextStep = 5;
const levelLabels = ["Unknown", "TRACE", "DEBUG", "INFO", "WARN", "ERROR", "FATAL"];
const allLevels = (1 << levelLabels.length) - 1;
const encoder = new TextEncoder();
const decoder = new TextDecoder("utf-8", { ignoreBOM: true });
const positions = ["line", "offset", "back", "end", "tail"];
const pageParameters = [...positions, "select", "bounds", "from", "through"];

function withPosition(rawURL, position, prefix = "", keys = positions) {
  const url = new URL(rawURL, location.href);
  for (const key of keys) {
    url.searchParams.delete(prefix + key);
    if (position[key] != null) url.searchParams.set(prefix + key, position[key]);
  }
  return url;
}

function linkPosition(link, prefix) {
  const params = new URL(link.href).searchParams;
  return Object.fromEntries(positions.map((key) => [key, params.get(prefix + key)]));
}

function selectionOffset(rows, node, index) {
  const element = node instanceof Element ? node : node.parentElement;
  const source = element?.closest("[data-file-text]");
  if (!source || !rows.contains(source)) return null;
  const prefix = document.createRange();
  prefix.selectNodeContents(source);
  prefix.setEnd(node, index);
  return Number(source.closest("[data-offset]").dataset.offset) + encoder.encode(prefix.toString()).length;
}

export function logPreview(text) {
  return text.replace(/[\u0000-\u0008\u000a-\u001f\u007f-\u009f\u061c\u200e\u200f\u2028-\u202e\u2066-\u2069]/g,
    (rune) => `⟦U+${rune.charCodeAt(0).toString(16).toUpperCase().padStart(4, "0")}⟧`);
}

function matchIndex(row, match) {
  if (row.line !== match?.line || row.offset > match.offset) return -1;
  const before = match.offset - row.offset;
  // Source offsets count UTF-8 bytes. DOM indices count UTF-16 code units.
  const bytes = encoder.encode(row.text);
  return before < bytes.length ? decoder.decode(bytes.subarray(0, before)).length : -1;
}

function renderText(source, row, match, isLog) {
  const preview = isLog ? logPreview : (text) => text;
  const index = matchIndex(row, match);
  if (index < 0) {
    source.textContent = preview(row.text);
    return;
  }
  const mark = document.createElement("mark");
  const end = index + match.length;
  mark.textContent = preview(row.text.slice(index, end));
  source.replaceChildren(preview(row.text.slice(0, index)), mark, preview(row.text.slice(end)));
}

function statusReason(status) {
  if (status === 404 || status === 403) return "unavailable";
  if (status === 409) return "stale";
  return "retry";
}

class ReaderFailure extends Error {}

function enhance(reader) {
  const el = (name) => reader.querySelector(`[data-file-${name}]`);
  const rowTemplate = el("row");
  if (!(rowTemplate instanceof HTMLTemplateElement)) return;
  const size = Number(reader.dataset.size);
  const sourceURL = new URL(reader.dataset.source, location.href);
  const pageURL = new URL(reader.dataset.page, location.href);
  const levelsURL = reader.dataset.levels ? new URL(reader.dataset.levels, location.href) : undefined;
  const isLog = Boolean(levelsURL);
  const lineCount = Number(reader.dataset.lines);
  const workerURL = reader.dataset.worker || new URL("./file-worker.js", import.meta.url);
  const rows = el("rows");
  const wrap = el("wrap");
  const jump = el("jump");
  const lineField = jump.querySelector('input[type="number"]').name;
  const prefix = lineField.slice(0, -"line".length);
  const previousPage = el("page-prev");
  const nextPage = el("page-next");
  const firstPage = el("start");
  const lastPage = el("end");
  const findForm = el("find");
  const query = findForm.elements.namedItem("query");
  const caseToggle = findForm.elements.namedItem("case");
  const previousMatch = el("find-prev");
  const nextMatch = el("find-next");
  const copyAll = el("copy-all");
  const copySelection = el("copy-selection");
  const cancel = el("cancel");
  const progress = el("progress");
  const status = el("status");
  const reload = el("reload");
  const recovery = el("copy-download");
  const continuation = el("continuation");
  const partialLine = el("prefix");
  const log = (name) => reader.querySelector(`[data-log-${name}]`);
  const filters = log("filters");
  const filterPrevious = log("filter-previous");
  const filterNext = log("filter-next");
  const showContext = log("context");
  const expandContext = log("expand");
  const returnToResults = log("return");
  const copyLines = log("copy");
  const reset = log("reset");
  const htmlPage = new URL(jump.action);
  for (const [key, value] of new FormData(jump)) {
    if (key !== lineField) htmlPage.searchParams.set(key, value);
  }

  if (sourceURL.origin !== location.origin || pageURL.origin !== location.origin ||
      !Number.isSafeInteger(size) || size < 0 ||
      (isLog && (levelsURL.origin !== location.origin || !Number.isSafeInteger(lineCount) || lineCount < 1))) return;

  let active;
  let trigger;
  let found;
  let ordinal = 0;
  let locked = false;
  let levels = allLevels;
  let filterResult;
  let view = { kind: "source", position: linkPosition({ href: location.href }, prefix) };
  let selectedRow;

  function notice(message, download = false) {
    status.hidden = !message;
    status.textContent = message;
    recovery.hidden = !download;
  }

  function finish(action) {
    if (active !== action) return;
    active = undefined;
    progress.hidden = true;
    cancel.hidden = true;
    rows.removeAttribute("aria-busy");
  }

  function stop() {
    if (!active) return;
    const action = active;
    action.abort();
    finish(action);
  }

  function start(message, max) {
    stop();
    const action = new AbortController();
    active = action;
    trigger = document.activeElement;
    notice(message);
    rows.setAttribute("aria-busy", "true");
    cancel.hidden = false;
    progress.hidden = max === 0;
    progress.max = Math.max(1, max);
    progress.value = 0;
    return action;
  }

  function updateMatches() {
    const singleOrNone = (found?.count ?? 0) <= 1;
    previousMatch.disabled = singleOrNone;
    nextMatch.disabled = singleOrNone;
  }

  function fail(error, fallback, download = false) {
    const reason = error instanceof ReaderFailure ? error.message : "retry";
    if (reason === "stale" || reason === "unavailable") {
      locked = true;
      rows.replaceChildren();
      rows.parentElement.hidden = true;
      partialLine.hidden = true;
      found = undefined;
      ordinal = 0;
      query.value = "";
      filterResult = undefined;
      view = { kind: "source" };
      selectedRow = undefined;
      for (const node of reader.querySelectorAll(
        "[data-file-controls], [data-file-page-prev], [data-file-page-next], [data-file-metadata], " +
        "[data-file-continuation], [data-file-start], [data-file-end], " +
        "[data-log-filters], [data-log-filter-previous], [data-log-filter-next], [data-log-context], " +
        "[data-log-expand], [data-log-return], [data-log-copy], [data-log-reset]"
      )) node.hidden = true;
      reload.hidden = reason !== "stale";
      notice(reason === "stale" ? "This file changed. Reload to open the latest version." : "This file is unavailable.");
      if (!reload.hidden) reload.focus();
      return;
    }
    notice(fallback, download);
  }

  function workerOperation(operation, args, action) {
    return new Promise((resolve, reject) => {
      const worker = new Worker(workerURL, { type: "module" });
      const onAbort = () => close(reject, new DOMException("Canceled", "AbortError"));
      function close(settle, value) {
        action.signal.removeEventListener("abort", onAbort);
        worker.terminate();
        settle(value);
      }
      action.signal.addEventListener("abort", onAbort, { once: true });
      worker.onmessage = ({ data }) => {
        if (action.signal.aborted) return;
        if (data.progress != null) {
          progress.value = data.progress;
        } else if (data.failure) {
          close(reject, new ReaderFailure(data.failure));
        } else {
          close(resolve, data.result);
        }
      };
      worker.onerror = () => close(reject, new ReaderFailure("retry"));
      worker.postMessage({ url: sourceURL.href, size, operation, ...args });
    });
  }

  function setPageLink(link, position) {
    link.hidden = !position;
    if (position) link.href = withPosition(htmlPage, position, prefix);
    else link.removeAttribute("href");
  }

  async function readPage(position, action) {
    const response = await fetch(withPosition(pageURL, position, "", pageParameters), {
      cache: "no-store", redirect: "error", mode: "same-origin", signal: action.signal,
    });
    if (!response.ok) throw new ReaderFailure(statusReason(response.status));
    const page = await response.json();
    action.signal.throwIfAborted();
    return page;
  }

  function prepareLogRow(item, number) {
    if (!(number instanceof HTMLButtonElement)) {
      const button = document.createElement("button");
      for (const attr of number.attributes) button.setAttribute(attr.name, attr.value);
      button.textContent = number.textContent;
      number.replaceWith(button);
      number = button;
    }
    number.type = "button";
    number.dataset.logLine = "";
    number.setAttribute("aria-label", `Select line ${item.dataset.line}`);
    number.setAttribute("aria-pressed", "false");
  }

  function updateLogControls() {
    const context = view.kind === "context";
    const filtered = view.kind === "filter";
    showContext.hidden = context;
    showContext.disabled = !rows.firstElementChild;
    expandContext.hidden = !context;
    expandContext.disabled = context && view.from === 1 && view.through === lineCount;
    returnToResults.hidden = !context && !(view.kind === "match" && filterResult);
    filterPrevious.hidden = filterNext.hidden = !filtered;
    filterPrevious.disabled = !filtered || filterResult.start === 0;
    filterNext.disabled = !filtered || filterResult.start + filterResult.lines.length >= filterResult.count;
  }

  function showPage(page, nextView) {
    const { match, kind, hit, position } = nextView;
    const fragment = document.createDocumentFragment();
    for (const row of page.rows ?? []) {
      const content = rowTemplate.content.cloneNode(true);
      const item = content.querySelector("[data-line]");
      const text = content.querySelector("[data-file-text]");
      const number = content.querySelector("[data-file-number]");
      item.dataset.line = row.line;
      item.dataset.offset = row.offset;
      item.toggleAttribute("data-continued", row.continued);
      number.textContent = row.line;
      if (isLog) {
        prepareLogRow(item, number);
        const level = content.querySelector("[data-file-level]");
        level.dataset.fileLevel = row.level;
        level.textContent = levelLabels[row.level] ?? levelLabels[0];
        item.toggleAttribute("data-log-hit", row.line === hit?.line);
        item.toggleAttribute("data-log-partial", row.partial);
      }
      renderText(text, row, match, isLog);
      fragment.append(content);
    }
    rows.replaceChildren(fragment);
    const pagePosition = (cursor) => cursor && { ...cursor, from: position.from, through: position.through };
    const previous = kind === "filter" ? undefined : pagePosition(page.previous);
    const next = kind === "filter" ? undefined : pagePosition(page.next);
    // The HTML links remain usable as source jumps when opened in a new tab.
    setPageLink(previousPage, previous && page.previous);
    setPageLink(nextPage, next && page.next);
    view = { ...nextView, previous, next };
    selectedRow = undefined;
    continuation.hidden = !page.continues || kind === "filter";
    partialLine.hidden = !page.starts_inside_line;
    const firstLine = page.rows?.at(0)?.line;
    const lastLine = page.rows?.at(-1)?.line;
    if (isLog) updateLogControls();
    if (kind === "context") {
      const visible = firstLine === lastLine ? `Showing line ${firstLine}` : `Showing lines ${firstLine}–${lastLine}`;
      notice(`Context lines ${view.from}–${view.through} · Hit line ${hit.line} · ${visible}`);
    } else if (kind === "filter") {
      const { count, start, lines } = filterResult;
      const clipped = page.rows?.some((row) => row.partial);
      notice(count
        ? `Showing ${start + 1}–${start + lines.length} of ${count} lines at selected levels.${clipped ? " Some previews are clipped. Select a line and show its context to read more." : ""}`
        : "No lines at the selected levels.");
    } else if (match) notice(`Match ${match.ordinal} of ${match.total} · Line ${match.line}`);
    else if (firstLine != null) notice(firstLine === lastLine ? `Line ${firstLine}` : `Lines ${firstLine}–${lastLine}`);
    else notice("No text on this page.");
  }

  function focusLine(line) {
    const target = typeof line === "number" ? rows.querySelector(`[data-line="${line}"] [data-log-line]`) : null;
    const region = target ?? rows.parentElement;
    region.focus({ preventScroll: true });
    region.scrollIntoView({ block: target ? "nearest" : "start", inline: "nearest" });
  }

  async function navigate(position, focus, nextView = { kind: "source" }, focusTarget) {
    if (locked) return;
    const action = start("Loading lines…", 0);
    try {
      const page = await readPage(position, action);
      showPage(page, { ...nextView, position });
      if (focus) {
        const line = page.rows?.some((row) => row.line === focusTarget) ? focusTarget : page.rows?.[0]?.line;
        focusLine(isLog ? line : undefined);
      }
      return true;
    } catch (error) {
      if (!action.signal.aborted) fail(error, "Couldn’t load these lines. Try again or download the original.", true);
    } finally {
      finish(action);
    }
  }

  async function search(target) {
    if (locked || !query.reportValidity() || !query.value) return;
    const action = start("Searching file…", size);
    try {
      let match = [found?.first, found?.last, ...(found?.matches ?? [])]
        .find((entry) => entry?.ordinal === target);
      if (!match) {
        const results = await workerOperation("find", {
          query: query.value, caseSensitive: caseToggle.checked, ordinal: target, levels, levelsURL: levelsURL?.href, lines: lineCount,
        }, action);
        action.signal.throwIfAborted();
        found = results;
        match = found.matches.find((entry) => entry.ordinal === target);
      }
      updateMatches();
      if (match) {
        const position = { offset: matchOffset(match) };
        if (isLog) Object.assign(position, { from: match.line, through: match.line });
        const page = await readPage(position, action);
        showPage(page, { kind: "match", position, match: { ...match, total: found.count } });
        if (isLog) focusLine(match.line);
        rows.querySelector("mark")?.scrollIntoView({ block: "nearest" });
        ordinal = match.ordinal;
      } else {
        ordinal = 0;
        notice(levels === allLevels ? "No matches in the file." : "No matches at the selected levels.");
      }
    } catch (error) {
      if (!action.signal.aborted) fail(error, "Couldn’t search this file. Try Find again.");
    } finally {
      finish(action);
    }
  }

  function matchOffset(match) {
    return match.offset - match.lineOffset + match.length * 4 <= rowBytes ? match.lineOffset : match.offset;
  }

  async function filter(startAt, selectedLevels) {
    if (locked) return;
    const action = start("Filtering log…", lineCount);
    try {
      const result = await workerOperation("filter", {
        levelsURL: levelsURL.href, lines: lineCount, levels: selectedLevels, start: startAt,
      }, action);
      const position = { select: result.lines.join(",") };
      const page = result.lines.length ? await readPage(position, action) : { rows: [] };
      action.signal.throwIfAborted();
      if (selectedLevels !== levels) resetMatches();
      levels = selectedLevels;
      filterResult = { ...result, start: startAt };
      showPage(page, { kind: "filter", position });
      focusLine(page.rows?.[0]?.line);
    } catch (error) {
      if (!action.signal.aborted) fail(error, "Couldn’t filter this log. Try Apply again.");
    } finally {
      finish(action);
    }
  }

  function visibleHit(page, hit) {
    return page.rows?.some((row) => {
      if (row.line !== hit.line) return false;
      if (!hit.match) return hit.offset == null || row.offset === hit.offset;
      const index = matchIndex(row, hit.match);
      return index >= 0 && index + hit.match.length <= row.text.length;
    });
  }

  async function context(hit, from, through, returnView) {
    if (locked) return;
    const action = start("Loading context…", 0);
    try {
      let position = { line: from, from, through };
      let page = await readPage(position, action);
      if (!visibleHit(page, hit)) {
        const offset = hit.match ? matchOffset(hit.match) : hit.offset;
        position = offset == null ? { line: hit.line, from, through } : { offset, from, through };
        page = await readPage(position, action);
      }
      showPage(page, { kind: "context", position, from, through, hit, match: hit.match, returnView });
      focusLine(hit.line);
      rows.querySelector("mark")?.scrollIntoView({ block: "nearest" });
    } catch (error) {
      if (!action.signal.aborted) fail(error, "Couldn’t load the surrounding lines. Try again.");
    } finally {
      finish(action);
    }
  }

  function returnToLogView() {
    const target = view.returnView ?? { kind: "filter", position: { select: filterResult.lines.join(",") } };
    if (target.kind === "filter" && !filterResult.lines.length) {
      stop();
      showPage({ rows: [] }, target);
      focusLine();
      return;
    }
    void navigate(target.position, true, target, view.hit?.line ?? view.match?.line);
  }

  function logHit(row) {
    const line = Number(row?.dataset.line);
    return {
      line, offset: row?.hasAttribute("data-continued") ? Number(row.dataset.offset) : undefined,
      match: line === view.match?.line ? view.match : undefined,
    };
  }

  function copyRange(startOffset, endOffset, action) {
    if (!Number.isSafeInteger(startOffset) || !Number.isSafeInteger(endOffset) ||
        startOffset < 0 || endOffset < startOffset || endOffset > size) throw new ReaderFailure("retry");
    const length = endOffset - startOffset;
    if (length > copyLimit) throw new ReaderFailure("copy-limit");
    progress.hidden = length === 0;
    progress.max = Math.max(1, length);
    return workerOperation("copy", { start: startOffset, end: endOffset }, action);
  }

  async function copy(load, length = 0) {
    if (locked) return;
    if (length > copyLimit) {
      notice("Copy is limited to 1 MiB. Download the original for the full file.", true);
      return;
    }
    if (!navigator.clipboard) {
      notice("Clipboard access is unavailable. Download the original to save a copy.", true);
      return;
    }
    const action = start("Preparing copy…", length);
    try {
      const data = load(action);
      if (navigator.clipboard.write && typeof ClipboardItem === "function") {
        // Promise-backed data lets browsers check clipboard permission during
        // the click, even when the authorized range still needs to be fetched.
        const item = data.then((bytes) => new Blob([bytes], { type: "text/plain" }));
        void item.catch(() => {});
        const writing = navigator.clipboard.write([new ClipboardItem({ "text/plain": item })]);
        void writing.catch(() => {});
        await data;
        await writing;
      } else {
        const bytes = await data;
        action.signal.throwIfAborted();
        await navigator.clipboard.writeText(decoder.decode(bytes));
      }
      action.signal.throwIfAborted();
      notice("Copied to clipboard.");
    } catch (error) {
      if (!action.signal.aborted) {
        const message = error.message === "copy-limit"
          ? "Copy is limited to 1 MiB. Download the original for the full file."
          : "Couldn’t copy. Download the original to save a copy.";
        fail(error, message, true);
      }
    } finally {
      action.abort();
      finish(action);
    }
  }

  for (const control of reader.querySelectorAll("[data-file-enhance]")) control.inert = false;
  findForm.autocomplete = "off";
  updateMatches();
  if (isLog) {
    if (copyAll) copyAll.hidden = true;
    if (copySelection) copySelection.hidden = true;
    for (const item of rows.children) prepareLogRow(item, item.querySelector("[data-file-number]"));
    for (const control of [filters, copyLines, reset]) control.hidden = false;
    updateLogControls();

    const inputs = [...filters.querySelectorAll('input[name="level"]')];
    for (const input of inputs) input.checked = true;
    filters.addEventListener("submit", (event) => {
      event.preventDefault();
      const checked = inputs.reduce((mask, input) => input.checked ? mask | (1 << Number(input.value)) : mask, 0);
      void filter(0, checked);
    });
    filterPrevious.addEventListener("click", () => void filter(Math.max(0, filterResult.start - filterPageLines), levels));
    filterNext.addEventListener("click", () => void filter(filterResult.start + filterResult.lines.length, levels));

    rows.addEventListener("click", (event) => {
      const button = event.target.closest("[data-log-line]");
      if (!button) return;
      rows.querySelector('[aria-pressed="true"]')?.setAttribute("aria-pressed", "false");
      button.setAttribute("aria-pressed", "true");
      selectedRow = logHit(button.closest("[data-line]"));
      if (view.kind !== "context") notice(`Line ${selectedRow.line} selected.`);
    });
    showContext.addEventListener("click", () => {
      const hit = selectedRow ?? (view.match && { line: view.match.line, match: view.match }) ??
        logHit(rows.firstElementChild);
      if (hit.line) void context(hit, Math.max(1, hit.line - contextStep), Math.min(lineCount, hit.line + contextStep), view);
    });
    expandContext.addEventListener("click", () => {
      if (view.kind !== "context") return;
      void context(view.hit, Math.max(1, view.from - contextStep), Math.min(lineCount, view.through + contextStep), view.returnView);
    });
    returnToResults.addEventListener("click", returnToLogView);

    copyLines.addEventListener("submit", (event) => {
      event.preventDefault();
      const values = new FormData(copyLines);
      const first = Number(values.get("first"));
      const last = Number(values.get("last") || first);
      if (!Number.isInteger(first) || !Number.isInteger(last) || first < 1 || last < first || last > lineCount) {
        notice(`Enter a line range between 1 and ${lineCount}, with the first line before or equal to the last.`);
        return;
      }
      void copy(async (action) => {
        const range = await readPage({ bounds: `${first},${last}` }, action);
        return copyRange(range.start, range.end, action);
      });
    });
    reset.addEventListener("click", async () => {
      if (!await navigate({ line: 1 }, true)) return;
      query.value = "";
      caseToggle.checked = false;
      resetMatches();
      levels = allLevels;
      filterResult = undefined;
      for (const input of inputs) input.checked = true;
      copyLines.reset();
      wrap.checked = true;
      reader.removeAttribute("data-no-wrap");
    });
  }
  wrap.addEventListener("change", () => reader.toggleAttribute("data-no-wrap", !wrap.checked));
  jump.addEventListener("submit", (event) => {
    event.preventDefault();
    void navigate({ line: new FormData(jump).get(lineField) }, true);
  });
  for (const link of [previousPage, nextPage, firstPage, lastPage].filter(Boolean)) {
    link.addEventListener("click", (event) => {
      if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
      event.preventDefault();
      if (link === firstPage) {
        void navigate({ line: 1 }, true);
        return;
      }
      if (link === lastPage) {
        void navigate({ tail: 1 }, true);
        return;
      }
      const position = link === previousPage ? view.previous : view.next;
      if (isLog && position) {
        void navigate(position, true, view);
        return;
      }
      void navigate(linkPosition(link, prefix), true);
    });
  }
  findForm.addEventListener("submit", (event) => {
    event.preventDefault();
    void search(1);
  });
  function resetMatches() {
    found = undefined;
    ordinal = 0;
    updateMatches();
  }
  function clearFind() {
    stop();
    resetMatches();
    view.match = undefined;
    if (view.hit) view.hit = { ...view.hit, match: undefined };
    if (view.returnView) view.returnView = { ...view.returnView, match: undefined };
    if (selectedRow) selectedRow.match = undefined;
    const mark = rows.querySelector("mark");
    if (mark) mark.replaceWith(mark.textContent);
    notice("");
  }
  query.addEventListener("input", clearFind);
  caseToggle.addEventListener("change", () => {
    const repeat = Boolean(found) || Boolean(active);
    clearFind();
    if (repeat) void search(1);
  });
  previousMatch.addEventListener("click", () => void search(ordinal <= 1 ? found.count : ordinal - 1));
  nextMatch.addEventListener("click", () => void search(ordinal >= found.count ? 1 : ordinal + 1));
  if (!isLog) copyAll.addEventListener("click", () => void copy((action) => copyRange(0, size, action), size));
  // Pressing the menu or its item would clear the selection they copy.
  if (!isLog) for (const control of [copySelection.closest("details").querySelector("summary"), copySelection]) {
    control.addEventListener("mousedown", (event) => event.preventDefault());
  }
  if (!isLog) copySelection.addEventListener("click", () => {
    const selection = window.getSelection();
    if (!selection?.rangeCount || selection.isCollapsed) {
      notice("Select text in this file, then choose Copy selection.");
      return;
    }
    const range = selection.getRangeAt(0);
    const start = selectionOffset(rows, range.startContainer, range.startOffset);
    const end = selectionOffset(rows, range.endContainer, range.endOffset);
    if (start == null || end == null || start >= end) {
      notice("Select a range within this page of the file.");
      return;
    }
    void copy((action) => copyRange(start, end, action), end - start);
  });
  cancel.addEventListener("click", () => {
    stop();
    notice("Canceled.");
    if (trigger instanceof HTMLElement) trigger.focus();
  });
  window.addEventListener("pagehide", stop);
  window.addEventListener("pageshow", (event) => {
    if (event.persisted) location.replace(reload.href);
  });
}

if (typeof document !== "undefined") {
  for (const reader of document.querySelectorAll("[data-file-reader]")) enhance(reader);
}
