const rowWindow = 32;
const columnWindow = 12;

function columnLetter(index) {
  let letter = "";
  for (let n = index + 1; n > 0; n = Math.floor((n - 1) / 26)) {
    letter = String.fromCharCode(65 + (n - 1) % 26) + letter;
  }
  return letter;
}

function columnIndex(value) {
  const text = value.trim().toUpperCase();
  if (!/^[A-Z]{1,8}$/.test(text)) return -1;
  return [...text].reduce((number, letter) => number * 26 + letter.charCodeAt(0) - 64, 0) - 1;
}

function csvButton(label, onClick) {
  const button = document.createElement("button");
  button.className = "btn btn--quiet";
  button.type = "button";
  button.textContent = label;
  button.addEventListener("click", onClick);
  return button;
}

function csvText(tag, className, text) {
  const part = document.createElement(tag);
  part.className = className;
  part.textContent = text;
  return part;
}

function csvFailure(reason) {
  return Object.assign(new Error(reason), { reason });
}

function csvClient(url, source, size, progress) {
  let worker, pending, sequence = 0;

  function dispose() {
    worker?.terminate();
    worker = undefined;
    pending?.reject(csvFailure("cancelled"));
    pending = undefined;
  }

  function request(type, fields) {
    return new Promise((resolve, reject) => {
      if (!worker) return reject(csvFailure("cancelled"));
      if (pending) return reject(csvFailure("retry"));
      const id = ++sequence;
      pending = { id, resolve, reject };
      worker.postMessage({ id, type, ...fields });
    });
  }

  async function open() {
    if (worker) return;
    worker = new Worker(url, { type: "module" });
    worker.onmessage = ({ data }) => {
      if (data.id !== pending?.id) return;
      if (data.type === "progress") {
        progress(data);
        return;
      }
      const call = pending;
      pending = undefined;
      if (data.type === "result") call.resolve(data.result);
      else call.reject(csvFailure(data.reason || "retry"));
    };
    worker.onerror = (event) => {
      event.preventDefault();
      const call = pending;
      pending = undefined;
      dispose();
      call?.reject(csvFailure("retry"));
    };
    await request("init", { url: source.href, size });
  }

  return { open, request, dispose, connected: () => !!worker };
}

import "./menu.js";
import "./combobox.js"; // signed-out readers have no shell to load these

export function enhanceCSVReader(reader) {
  const element = (name) => reader.querySelector(`[data-csv-${name}]`);
  const action = (name) => element(`action="${name}"`);
  const protectedContent = element("protected");
  if (!protectedContent) return;

  let source, workerURL;
  const size = Number(reader.dataset.size);
  try {
    source = new URL(reader.dataset.source, location.href);
    workerURL = new URL(reader.dataset.worker, location.href);
  } catch {
    return;
  }
  if (source.origin !== location.origin || workerURL.origin !== location.origin ||
      !Number.isSafeInteger(size) || size <= 0) return;

  const status = element("status");
  const activity = status.parentElement;
  const bar = element("progress");
  const grid = element("grid");
  const viewport = element("viewport");
  const pager = element("pager");
  const header = element("header");
  const findForm = element("find");
  const filterForm = element("filter");
  const sortForm = element("sort");
  const inspector = element("inspector");
  const confirm = element("confirm");
  const extended = action("extend");
  const copy = action("copy");
  let criteria = { hasHeader: header?.dataset.enabled === "true", find: "", filters: [], sort: null };
  let page = grid ? {
    rowStart: Number(grid.dataset.row), columnStart: Number(grid.dataset.column),
    matched: Number(grid.dataset.total), columns: Number(grid.dataset.columns),
  } : null;
  let blocked = false, operationSignal, workerHasView = false;
  let selected, anchor, cellNodes = new Map(), rangeMode = false, keyOrigin, retry, pendingCopy;
  const format = new Intl.NumberFormat(document.documentElement.lang || "en");
  const client = csvClient(workerURL, source, size, progress);

  function progress({ phase, loaded, total }) {
    const label = { load: "Reading CSV", filter: "Filtering rows", sort: "Sorting rows", copy: "Preparing copy" }[phase];
    if (!label) return;
    const changed = bar.dataset.phase !== phase;
    if (changed) status.textContent = label + "…";
    bar.dataset.phase = phase;
    bar.hidden = false;
    if (total > 0) {
      bar.max = total;
      bar.value = loaded;
    } else bar.removeAttribute("value");
  }

  function loseAccess(stale) {
    blocked = true;
    client.dispose();
    pendingCopy = undefined;
    if (confirm.open) confirm.close();
    protectedContent.before(activity);
    protectedContent.replaceChildren();
    protectedContent.hidden = true;
    cellNodes.clear();
    page = null;
    selected = anchor = keyOrigin = retry = undefined;
    criteria = undefined;
    status.textContent = stale ? "This file changed. Reload the artifact to read its current version." : "This file is no longer available.";
    element("reload").hidden = !stale;
    activity.tabIndex = -1;
    activity.focus();
  }

  function handleError(error, operation) {
    if (error.reason === "stale" || error.reason === "unavailable") {
      loseAccess(error.reason === "stale");
    } else if (error.reason === "copy-limit") {
      status.textContent = "This selection exceeds the 1 MiB clipboard limit. Select fewer cells or download the original.";
    } else if (error.reason === "query") {
      status.textContent = "The sheet could not apply these controls. Check the column and query.";
    } else if (error.reason === "cancelled" || error.name === "AbortError") {
      status.textContent = "Operation cancelled.";
    } else {
      workerHasView = false;
      client.dispose();
      status.textContent = "The sheet operation failed. Retry, reopen Sheet, or open Source.";
      retry = operation;
      action("retry").hidden = false;
    }
  }

  async function run(operation, label = "Reading sheet…") {
    if (operationSignal || blocked) return;
    operationSignal = new AbortController();
    retry = undefined;
    action("retry").hidden = true;
    status.textContent = label;
    action("cancel").hidden = false;
    grid?.setAttribute("aria-busy", "true");
    try {
      await operation();
    } catch (error) {
      handleError(error, operation);
    } finally {
      operationSignal = undefined;
      bar.hidden = true;
      delete bar.dataset.phase;
      action("cancel").hidden = true;
      grid?.removeAttribute("aria-busy");
      if (!blocked) syncSelection();
    }
  }

  async function checkAccess() {
    const response = await fetch(source, {
      method: "HEAD", credentials: "same-origin", cache: "no-store", signal: operationSignal.signal,
    });
    if (response.status === 409) throw csvFailure("stale");
    if ([401, 403, 404, 410].includes(response.status)) throw csvFailure("unavailable");
    if (!response.ok) throw csvFailure("retry");
  }

  action("cancel").addEventListener("click", () => {
    operationSignal?.abort();
    workerHasView = false;
    client.dispose();
  });
  action("retry").addEventListener("click", () => {
    if (retry) run(retry);
  });
  window.addEventListener("pagehide", () => {
    operationSignal?.abort();
    client.dispose();
    pendingCopy = undefined;
  });
  window.addEventListener("pageshow", (event) => {
    if (event.persisted) location.reload();
  });

  const enhanced = Boolean(grid) && typeof Worker === "function";
  for (const node of reader.querySelectorAll("[data-csv-enhance]")) {
    node.inert = false;
    node.hidden = !enhanced;
  }
  if (!enhanced) return;
  grid.setAttribute("role", "grid");
  grid.setAttribute("aria-multiselectable", "true");
  grid.setAttribute("aria-describedby", reader.id + "-keys");
  viewport.tabIndex = -1;

  function coordinates(node) {
    return {
      record: Number(node.dataset.record),
      row: node.dataset.position === undefined ? -1 : Number(node.dataset.position),
      column: Number(node.dataset.column) - 1,
    };
  }

  const key = (row, column) => `${row}:${column}`;

  function indexCells() {
    cellNodes = new Map();
    for (const node of grid.querySelectorAll("[data-csv-cell]")) {
      const point = coordinates(node);
      cellNodes.set(key(point.row, point.column), node);
      node.tabIndex = -1;
    }
    const current = selected && cellNodes.get(key(selected.row, selected.column));
    const first = grid.tBodies[0].querySelector("[data-csv-cell]") || cellNodes.values().next().value;
    if (current || first) (current || first).tabIndex = 0;
    grid.setAttribute("aria-rowcount", page.matched + 1);
    grid.setAttribute("aria-colcount", page.columns + 1);
    grid.tHead.rows[0].setAttribute("aria-rowindex", "1");
    for (const row of grid.tBodies[0].rows) {
      const cell = row.querySelector("[data-position]");
      if (cell) row.setAttribute("aria-rowindex", Number(cell.dataset.position) + 2);
    }
    for (const cell of grid.querySelectorAll("th, td")) {
      cell.setAttribute("aria-colindex", cell.dataset.column ? Number(cell.dataset.column) + 1 : 1);
    }
  }

  function rectangle() {
    if (!selected || selected.row < 0) return null;
    const first = anchor || selected;
    return {
      rowStart: Math.min(first.row, selected.row), rowEnd: Math.max(first.row, selected.row),
      columnStart: Math.min(first.column, selected.column), columnEnd: Math.max(first.column, selected.column),
    };
  }

  function syncSelection() {
    if (!grid) return;
    const bounds = rectangle();
    const includes = ({ row, column }) => bounds && row >= bounds.rowStart && row <= bounds.rowEnd &&
      column >= bounds.columnStart && column <= bounds.columnEnd;
    for (const node of cellNodes.values()) {
      const cell = node.closest("td");
      if (cell) cell.setAttribute("aria-selected", includes(coordinates(node)) ? "true" : "false");
    }
    const count = bounds ? (bounds.rowEnd - bounds.rowStart + 1) * (bounds.columnEnd - bounds.columnStart + 1) : 0;
    extended.disabled = !bounds;
    extended.setAttribute("aria-pressed", String(rangeMode));
    copy.disabled = !bounds;
    copy.textContent = count <= 1 ? "Copy cell" : "Copy range";
    element("selection").textContent = count ? `${format.format(count)} ${count === 1 ? "cell" : "cells"} selected` : "";
  }

  function select(point, extend, focus = true) {
    if (!extend || !anchor || point.row < 0) anchor = point.row < 0 ? undefined : point;
    selected = point;
    indexCells();
    const node = cellNodes.get(key(point.row, point.column));
    if (focus && node) {
      node.focus({ preventScroll: true });
      node.scrollIntoView({ block: "nearest", inline: "nearest" });
    }
    syncSelection();
  }

  function valueNode(node, cell) {
    if (cell === null) node.append(csvText("span", "csv-file__mark", "Missing"));
    else if (!cell.text && !cell.more) node.append(csvText("span", "csv-file__mark", "Empty"));
    else {
      node.append(csvText("bdi", "csv-file__value", cell.text));
      if (cell.more) node.append(csvText("span", "csv-file__mark", "Continues"));
    }
  }

  function cellButton(className, record, column, row) {
    const node = document.createElement("button");
    node.type = "button";
    node.className = className;
    node.dataset.csvCell = "";
    node.dataset.record = record;
    node.dataset.column = column + 1;
    if (row !== undefined) node.dataset.position = row;
    return node;
  }

  function paintPage(data) {
    page = data;
    const columnEnd = Math.min(data.columns, data.columnStart + columnWindow);
    const columns = Array.from({ length: columnEnd - data.columnStart }, (_, i) => i + data.columnStart);
    const heading = document.createElement("tr");
    const recordHeading = csvText("th", "csv-file__record", "Record");
    recordHeading.scope = "col";
    heading.append(recordHeading);
    for (const [i, column] of columns.entries()) {
      const th = document.createElement("th");
      th.scope = "col";
      th.dataset.column = column + 1;
      if (criteria.sort?.column === column) {
        th.setAttribute("aria-sort", criteria.sort.direction === "asc" ? "ascending" : "descending");
      }
      const label = data.headers?.[i];
      const body = data.hasHeader ? cellButton("csv-file__heading", 1, column) : csvText("span", "csv-file__heading", "");
      body.append(csvText("span", "csv-file__letter", columnLetter(column)));
      if (label?.text) body.append(csvText("bdi", "csv-file__label", label.text));
      if (label?.more) body.append(csvText("span", "csv-file__mark", "Continues"));
      th.append(body);
      heading.append(th);
    }
    grid.tHead.replaceChildren(heading);
    const rows = data.rows.map(({ record, cells }, i) => {
      const tr = document.createElement("tr");
      const th = csvText("th", "csv-file__record", record);
      th.scope = "row";
      tr.append(th);
      for (const [j, column] of columns.entries()) {
        const td = document.createElement("td");
        td.dataset.column = column + 1;
        const node = cellButton("csv-file__cell", record, column, data.rowStart + i);
        valueNode(node, cells[j]);
        td.append(node);
        tr.append(td);
      }
      return tr;
    });
    grid.tBodies[0].replaceChildren(...rows);
    grid.hidden = !data.columns;
    element("count").textContent = `${format.format(data.matched)} of ${format.format(data.total)} data rows · ${data.hasHeader ? "First record as header" : "No header"}`;
    element("empty").hidden = data.matched > 0;
    element("empty").textContent = data.total ? "No rows match this find and filters." : "This sheet has no data rows.";
    header.textContent = data.hasHeader ? "Show header as data" : "Use first record as header";
    const sort = criteria.sort;
    element("order").textContent = sort ? `Sorted by ${columnLetter(sort.column)} · ${sort.mode} · ${sort.direction === "asc" ? "ascending" : "descending"}` : "";
    paintPager(columnEnd);
    indexCells();
    syncSelection();
  }

  function paintPager(columnEnd) {
    const go = (label, row, column) => csvButton(label, () => movePage(row, column, label));
    const rowButtons = csvText("div", "text-file__form", "");
    rowButtons.setAttribute("role", "group");
    rowButtons.setAttribute("aria-label", "Row pages");
    if (page.rowStart > 0) rowButtons.append(go("Previous rows", Math.max(0, page.rowStart - rowWindow), page.columnStart));
    if (page.rowStart + rowWindow < page.matched) rowButtons.append(go("Next rows", page.rowStart + rowWindow, page.columnStart));
    if (page.matched) rowButtons.append(csvText("span", "muted", `Rows ${format.format(page.rowStart + 1)}–${format.format(page.rowStart + page.rows.length)}`));
    const columnButtons = csvText("div", "text-file__form", "");
    columnButtons.setAttribute("role", "group");
    columnButtons.setAttribute("aria-label", "Column pages");
    if (page.columnStart > 0) columnButtons.append(go("Previous columns", page.rowStart, Math.max(0, page.columnStart - columnWindow)));
    if (columnEnd < page.columns) columnButtons.append(go("Next columns", page.rowStart, columnEnd));
    columnButtons.append(csvText("span", "muted", `Columns ${columnLetter(page.columnStart)}–${columnLetter(columnEnd - 1)}`));
    pager.replaceChildren(rowButtons, columnButtons);
  }

  // The forms are in closed menus; their toggles can take the focus.
  const toggle = (form) => form.closest("details").querySelector("summary");

  function updateFilters() {
    const filters = element("filters");
    filters.replaceChildren();
    filters.hidden = !criteria.filters.length;
    for (const { column, query } of criteria.filters) {
      const item = document.createElement("li");
      const label = columnLetter(column);
      const remove = csvButton("Remove", () => apply({ filters: criteria.filters.filter((entry) => entry.column !== column) }, toggle(filterForm)));
      remove.setAttribute("aria-label", `Remove filter for column ${label}`);
      item.append(csvText("bdi", "csv-file__filter-value", `${label} contains ${query}`), remove);
      filters.append(item);
    }
    action("clear").disabled = !criteria.find && !criteria.filters.length && !criteria.sort;
  }

  async function ensureView() {
    await client.open();
    if (workerHasView) return;
    await client.request("view", { ...criteria, rowStart: page.rowStart, columnStart: page.columnStart });
    workerHasView = true;
  }

  function apply(changes, focus) {
    run(async () => {
      const next = { ...criteria, ...changes };
      await client.open();
      const result = await client.request("view", { ...next, rowStart: 0, columnStart: page.columnStart });
      workerHasView = true;
      criteria = next;
      selected = anchor = undefined;
      rangeMode = false;
      inspector.hidden = true;
      inspector.querySelectorAll(":scope > :not(h2)").forEach((node) => node.remove());
      paintPage(result);
      updateFilters();
      if (focus?.isConnected) focus.focus();
      status.textContent = "";
    });
  }

  function movePage(row, column, focusLabel) {
    run(async () => {
      await ensureView();
      paintPage(await client.request("page", { rowStart: row, columnStart: column }));
      viewport.scrollTo(0, 0);
      const buttons = [...pager.querySelectorAll("button")];
      (buttons.find((button) => button.textContent === focusLabel) || buttons[0] || viewport).focus();
      status.textContent = "";
    });
  }

  function showInspector(point, text, continuation, { offset = 0, focus = true } = {}) {
    const heading = inspector.querySelector("h2");
    const position = csvText("p", "muted", `Record ${format.format(point.record)} · ${columnLetter(point.column)}`);
    inspector.replaceChildren(heading, position);
    if (offset) inspector.append(csvText("p", "muted", "Continued value"));
    inspector.append(csvText("pre", "csv-file__inspected", text));
    if (continuation) inspector.append(continuation);
    inspector.hidden = false;
    inspector.tabIndex = -1;
    if (focus) inspector.focus();
  }

  function inspectPreview(point, link, focus) {
    const value = link.querySelector(".csv-file__value, .csv-file__label")?.textContent;
    const mark = link.querySelector(".csv-file__mark")?.textContent;
    let continuation;
    if (mark === "Continues") {
      continuation = csvText("a", "btn btn--quiet", "Open full cell");
      continuation.href = link.href;
    }
    showInspector(point, value ?? (mark === "Missing" ? "Missing cell" : "Empty cell"), continuation, { focus });
  }

  function inspect(point, offset = 0, focus = true) {
    run(async () => {
      await client.open();
      const data = await client.request("inspect", { record: point.record, column: point.column, offset });
      const text = data === null ? "Missing cell" : data.text || (data.more ? "" : "Empty cell");
      const more = data?.more ? csvButton("Continue cell", () => inspect(point, data.nextOffset)) : null;
      showInspector(point, text, more, { offset, focus });
      status.textContent = "";
    }, "Reading cell…");
  }

  // Start the clipboard operation during the user's click, while the
  // authorized worker result (or a final access check) is still pending.
  async function writeClipboard(text) {
    text.catch(() => {});
    try {
      if (typeof ClipboardItem === "function" && navigator.clipboard.write) {
        const plain = text.then((value) => new Blob([value], { type: "text/plain" }));
        plain.catch(() => {});
        await navigator.clipboard.write([new ClipboardItem({ "text/plain": plain })]);
      } else {
        await navigator.clipboard.writeText(await text);
      }
      return true;
    } catch {
      return false;
    }
  }

  function reportCopy(copied) {
    status.textContent = copied ? "Selection copied." :
      "Clipboard access failed. Select the cell text in the inspector or download the original.";
  }

  action("copy").addEventListener("click", () => {
    const bounds = rectangle();
    if (!bounds) return;
    run(async () => {
      const prepared = (async () => {
        await ensureView();
        return client.request("copy", bounds);
      })();
      const writing = writeClipboard(prepared.then((result) => {
        if (result.risk) throw csvFailure("formula-confirmation");
        return result.text;
      }));
      const result = await prepared;
      if (result.risk) {
        pendingCopy = result.text;
        confirm.returnValue = "";
        confirm.showModal();
        status.textContent = "";
      } else {
        reportCopy(await writing);
      }
    }, "Preparing copy…");
  });
  confirm.addEventListener("close", () => {
    if (!confirm.open) pendingCopy = undefined;
  });
  confirm.querySelector("form").addEventListener("submit", (event) => {
    if (event.submitter?.value !== "copy" || pendingCopy === undefined) return;
    event.preventDefault();
    const text = pendingCopy;
    pendingCopy = undefined;
    confirm.close();
    run(async () => {
      const authorized = checkAccess().then(() => text);
      const writing = writeClipboard(authorized);
      await authorized;
      reportCopy(await writing);
    }, "Checking selection…");
  });
  extended.addEventListener("click", () => {
    rangeMode = !rangeMode;
    syncSelection();
  });

  pager.addEventListener("click", (event) => {
    const link = event.target.closest("[data-csv-step]");
    if (!link || !rangeMode || retry || event.ctrlKey || event.metaKey || event.shiftKey) return;
    event.preventDefault();
    let { rowStart, columnStart } = page;
    switch (link.dataset.csvStep) {
      case "continue": break; // Expand the current server window in place.
      case "previous-rows": rowStart = Math.max(0, rowStart - rowWindow); break;
      case "next-rows": rowStart += rowWindow; break;
      case "previous-columns": columnStart = Math.max(0, columnStart - columnWindow); break;
      case "next-columns": columnStart += columnWindow; break;
    }
    movePage(rowStart, columnStart, link.textContent.trim());
  });

  function validColumn(form) {
    const field = form.elements.namedItem("column");
    const column = columnIndex(field.value);
    if (column >= 0 && column < page.columns) return column;
    status.textContent = `Enter a column from A to ${columnLetter(page.columns - 1)}.`;
    field.focus();
    return -1;
  }

  header.addEventListener("click", (event) => {
    if (event.ctrlKey || event.metaKey || event.shiftKey) return;
    event.preventDefault();
    apply({ hasHeader: !criteria.hasHeader });
  });
  findForm.addEventListener("submit", (event) => {
    event.preventDefault();
    apply({ find: findForm.elements.namedItem("query").value });
  });
  filterForm.addEventListener("submit", (event) => {
    event.preventDefault();
    const column = validColumn(filterForm);
    if (column < 0) return;
    const query = filterForm.elements.namedItem("query").value;
    const filters = criteria.filters.filter((item) => item.column !== column);
    if (query) filters.push({ column, query });
    apply({ filters });
  });
  sortForm.addEventListener("submit", (event) => {
    event.preventDefault();
    const column = validColumn(sortForm);
    if (column < 0) return;
    apply({ sort: {
      column, mode: sortForm.elements.namedItem("mode").value, direction: sortForm.elements.namedItem("direction").value,
    } });
  });
  action("clear").addEventListener("click", () => {
    findForm.reset();
    filterForm.reset();
    sortForm.reset();
    apply({ find: "", filters: [], sort: null }, toggle(findForm));
  });

  grid.addEventListener("focusin", (event) => {
    const node = event.target.closest("[data-csv-cell]");
    if (!node) return;
    const point = coordinates(node);
    if (selected?.record === point.record && selected.column === point.column) return;
    // A pointer can move focus before its click. Preserve the anchor until the
    // click decides whether it extends the range.
    keyOrigin = keyOrigin || selected;
    selected = point;
    syncSelection();
  });

  grid.addEventListener("click", (event) => {
    const node = event.target.closest("[data-csv-cell]");
    if (!node || event.ctrlKey || event.metaKey) return;
    event.preventDefault();
    if (operationSignal || blocked) return;
    const point = coordinates(node);
    const extend = event.shiftKey || rangeMode;
    if (extend && !anchor && keyOrigin?.row >= 0) anchor = keyOrigin;
    keyOrigin = undefined;
    select(point, extend, false);
    if (!extend) {
      if (!client.connected() && node instanceof HTMLAnchorElement) inspectPreview(point, node, event.detail === 0);
      else inspect(point, 0, event.detail === 0);
    }
  });

  grid.addEventListener("keydown", (event) => {
    const node = event.target.closest("[data-csv-cell]");
    if (!node || operationSignal || blocked) return;
    const point = coordinates(node);
    const steps = { ArrowDown: [1, 0], ArrowUp: [-1, 0], ArrowRight: [0, 1], ArrowLeft: [0, -1] };
    const step = steps[event.key];
    if (event.key.toLowerCase() === "c" && (event.ctrlKey || event.metaKey) && !getSelection()?.toString()) {
      event.preventDefault();
      if (!selected) select(point, false, false);
      copy.click();
      return;
    }
    if (event.key === " " && node instanceof HTMLAnchorElement) {
      event.preventDefault();
      node.click();
      return;
    }
    if (!step) return;
    event.preventDefault();
    const headerRow = criteria.hasHeader ? -1 : 0;
    const row = Math.max(headerRow, Math.min(page.matched - 1, point.row + step[0]));
    const column = Math.max(0, Math.min(page.columns - 1, point.column + step[1]));
    const extend = (event.shiftKey || rangeMode) && point.row >= 0;
    if (extend && !anchor) anchor = point;
    keyOrigin = undefined;
    const loaded = cellNodes.get(key(row, column));
    if (loaded) {
      select(coordinates(loaded), extend);
      return;
    }
    run(async () => {
      await ensureView();
      const rowStart = row >= page.rowStart && row < page.rowStart + rowWindow ? page.rowStart : Math.max(0, Math.floor(row / rowWindow) * rowWindow);
      const columnStart = column >= page.columnStart && column < page.columnStart + columnWindow ? page.columnStart : Math.floor(column / columnWindow) * columnWindow;
      paintPage(await client.request("page", { rowStart, columnStart }));
      const next = cellNodes.get(key(row, column));
      if (next) select(coordinates(next), extend);
      status.textContent = "";
    });
  });
  indexCells();
  syncSelection();
}
for (const reader of document.querySelectorAll("[data-csv-reader]")) enhanceCSVReader(reader);
