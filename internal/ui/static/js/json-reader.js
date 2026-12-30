import "./menu.js";
import {
  addChildren, brackets, countLabel, foldAction, foldable, hasEarlier, initialTree, loadedCount,
  maxLoaded, maxPins, nodePath, openBytes, pinBelow, plural, pointerLabel, prune, remaining, replace, reveal, setAll, visible,
} from "./json-tree.js";

const maxPageHistory = 32;

/** Enhances a JSON file, or its source viewer, until signal aborts. */
export function enhanceJSONReader(reader, signal) {
  const element = (name) => reader.querySelector(`[data-json-${name}]`);
  const action = (name) => element(`action="${name}"`);
  const protectedContent = element("protected");
  const tree = element("tree");
  const status = element("status");
  const activity = status?.parentElement;
  const progress = element("progress");
  const reload = element("reload");
  const text = element("text");
  const facts = element("facts");
  const pathLabel = element("path");
  const chevron = element("chevron");
  const findForm = element("find");
  const query = findForm?.elements.namedItem("query");
  const viewLinks = [...reader.querySelectorAll("[data-json-view]")];
  const panels = [...reader.querySelectorAll("[data-json-panel]")];
  const viewLabel = element("view-label");
  const viewLink = (mode) => viewLinks.find((link) => link.dataset.jsonView === mode);
  const panel = (mode) => panels.find((node) => node.dataset.jsonPanel === mode ||
    (isTransform(mode) && node.dataset.jsonPanel === "transform"));

  let source, workerURL, initial;
  const size = Number(reader.dataset.size);
  try {
    source = new URL(reader.dataset.source, location.href);
    workerURL = new URL(reader.dataset.worker, location.href);
    initial = tree?.dataset.jsonInitial && JSON.parse(tree.dataset.jsonInitial);
  } catch {
    return;
  }
  if (source.origin !== location.origin || workerURL.origin !== location.origin ||
      !Number.isSafeInteger(size) || size <= 0 || !protectedContent || !status ||
      (tree && !initial?.root)) return;

  let mode = reader.dataset.view || "tree";
  let root = initial && initialTree(initial);
  // The tab stop: a value, or one of its "show more" lines. Its value is the
  // selected one.
  let current = root && { start: root.row.start, part: "row" };
  const elements = new WeakMap();
  let match;
  let matchWindow = [];
  let task;
  let lastOperation;
  let locked = false;
  let transform = { cursor: undefined, next: undefined, history: [] };

  function setHidden(node, hidden) {
    if (node) node.hidden = hidden;
  }

  function setDisabled(node, disabled) {
    if (node) node.disabled = disabled;
  }

  function notice(message) {
    status.textContent = message;
  }

  function isTransform(view) {
    return view === "formatted" || view === "minified";
  }

  function renderControls() {
    const inTree = mode === "tree" && Boolean(root);
    const path = inTree ? selectedPath() : [];
    const row = path.at(-1);
    setHidden(findForm, !inTree);
    for (const name of ["fold-all", "copy-value", "previous-match", "next-match"]) setHidden(action(name), !inTree);
    setDisabled(action("previous-match"), !match || match.count < 2);
    setDisabled(action("next-match"), !match || match.count < 2);
    setHidden(action("copy-view"), inTree);
    setHidden(action("open-original"), !inTree ||
      !(row?.keyContinues || row?.continues || row?.start === match?.selectedStart));
    const fold = inTree ? foldAction(root) : undefined;
    const foldAll = action("fold-all");
    setDisabled(foldAll, !fold);
    if (foldAll) {
      foldAll.title = fold === "fold" ? "Collapse all" : "Expand all";
      const label = foldAll.querySelector(".file-tools__label");
      if (label) label.textContent = foldAll.title;
    }
    setHidden(pathLabel, path.length < 2);
    setHidden(action("copy-pointer"), path.length < 2);
    setHidden(facts, path.length > 1);
    if (pathLabel) pathLabel.textContent = path.length > 1 ? pointerLabel(path) : "";
    setHidden(action("previous-page"), !isTransform(mode));
    setHidden(action("next-page"), !isTransform(mode));
    setDisabled(action("previous-page"), !transform.history.length);
    setDisabled(action("next-page"), !transform.next);
    setHidden(action("first-page"), !isTransform(mode) || !transform.cursor);
    for (const link of viewLinks) {
      const shown = link.dataset.jsonView === mode;
      if (shown) link.setAttribute("aria-current", "true");
      else link.removeAttribute("aria-current");
      const label = shown && link.querySelector(".pick__label");
      if (label && viewLabel) viewLabel.textContent = label.textContent;
    }
    for (const node of panels) node.hidden = node !== panel(mode);
  }

  function selectedPath() {
    return root && current ? nodePath(root, current.start).map((node) => node.row) : [];
  }

  function part(parent, className, text, name = "span") {
    const node = document.createElement(name);
    if (className) node.className = className;
    node.textContent = text;
    parent.append(node);
    return node;
  }

  function line(className, level) {
    const node = document.createElement("div");
    node.className = className;
    node.style.setProperty("--json-level", level);
    return node;
  }

  function treeitem(node, level, start, name) {
    node.setAttribute("role", "treeitem");
    node.setAttribute("aria-level", level + 1);
    node.dataset.jsonStart = start;
    node.dataset.jsonPart = name;
    node.tabIndex = -1;
    return node;
  }

  function lexeme(parent, className, text, continues) {
    part(parent, className, visible(text) + (continues ? "…" : ""), "bdi");
  }

  function lineFor({ row, open, page }, parent, level) {
    const opened = Boolean(open && page && foldable(row));
    const node = treeitem(line("json-line", level), level, row.start, "row");
    node.setAttribute("aria-posinset", row.index + 1);
    node.setAttribute("aria-setsize", parent?.count ?? 1);
    if (foldable(row)) {
      node.classList.add("json-line--fold");
      node.setAttribute("aria-expanded", String(opened));
      if (chevron) node.append(chevron.content.cloneNode(true));
    }
    const text = part(node, "json-line__text", "");
    if (row.key) {
      lexeme(text, "json-key", row.key, row.keyContinues);
      part(text, "json-mark", ": ");
    }
    const comma = parent && row.index < parent.count - 1 ? "," : "";
    if (row.count === undefined) {
      lexeme(text, "json-" + row.kind, row.preview ?? "", row.continues);
      part(text, "json-mark", comma);
    } else {
      const mark = brackets(row);
      part(text, "json-mark", opened ? mark.open : mark.open + (foldable(row) ? "…" : "") + mark.close + comma);
      if (!opened && foldable(row)) part(node, "json-line__count", countLabel(row));
    }
    if (row.continues || row.keyContinues) {
      const more = part(node, "json-line__continues", "Open in Original", "button");
      more.type = "button";
      more.tabIndex = -1;
    }
    return node;
  }

  // An unchanged node keeps its elements, so a fold touches one branch.
  function branch(node, parent, level, pins) {
    const known = elements.get(node);
    if (known) return known;
    const { row, open, page } = node;
    let element = lineFor(node, parent, level);
    if (open && page && foldable(row)) {
      const head = element;
      element = document.createElement("div");
      element.className = "json-branch";
      const pinned = Boolean(row.key) && pins < maxPins;
      if (pinned) {
        element.classList.add("json-branch--pinned");
        head.style.setProperty("--json-pin", pins);
      }
      element.append(head);
      const more = (name, label) => {
        const pager = treeitem(line("json-line json-line--more", level + 1), level + 1, row.start, name);
        pager.textContent = label;
        element.append(pager);
      };
      if (hasEarlier(page)) more("earlier", "Show from the start");
      for (const child of page.children) element.append(branch(child, row, level + 1, pins + Number(pinned)));
      if (page.next) more("more", moreLabel(node));
      const close = line("json-line", level);
      close.setAttribute("aria-hidden", "true");
      const last = parent && row.index < parent.count - 1 ? "," : "";
      part(part(close, "json-line__text", ""), "json-mark", brackets(row).close + last);
      element.append(close);
    }
    elements.set(node, element);
    return element;
  }

  function moreLabel(node) {
    const { page, row } = node;
    return page.partial ? "Show the " + (row.kind === "object" ? "keys" : "items") + " after this"
      : "Show more, " + plural(remaining(node), row.kind === "object" ? "key" : "item") + " left";
  }

  const items = () => [...tree.querySelectorAll('[role="treeitem"]')];
  const itemFor = ({ start, part: name }) =>
    tree.querySelector(`[data-json-start="${start}"][data-json-part="${name}"]`);

  function renderTree(moveFocus = false) {
    if (!tree || !root) return;
    const focused = tree.contains(document.activeElement);
    const element = branch(root, undefined, 0, 0);
    if (tree.firstElementChild !== element || tree.childElementCount > 1) tree.replaceChildren(element);
    if (!itemFor(current)) current = { start: root.row.start, part: "row" };
    for (const item of tree.querySelectorAll('[tabindex="0"], [aria-current]')) {
      item.tabIndex = -1;
      item.removeAttribute("aria-selected");
      item.removeAttribute("aria-current");
    }
    const item = itemFor(current);
    item.tabIndex = 0;
    item.setAttribute("aria-selected", "true");
    if (match && match.selectedStart === current.start && current.part === "row") item.setAttribute("aria-current", "true");
    renderControls();
    if (moveFocus || focused) item.focus({ preventScroll: !moveFocus });
  }

  function update(next, start, focus = true) {
    root = next;
    if (start !== undefined) current = { start, part: "row" };
    renderTree(focus);
  }

  function move(item) {
    if (!item) return;
    current = { start: Number(item.dataset.jsonStart), part: item.dataset.jsonPart };
    renderTree(true);
  }

  function stop() {
    const running = task;
    if (!running) return;
    task = undefined;
    running.controller.abort();
    setHidden(progress, true);
    setHidden(action("cancel"), true);
    panel(mode)?.removeAttribute("aria-busy");
  }

  function workerJob(args, running) {
    return new Promise((resolve, reject) => {
      const signal = running.controller.signal;
      signal.throwIfAborted();
      const worker = new Worker(workerURL, { type: "module" });
      const dispose = () => {
        signal.removeEventListener("abort", abort);
        worker.terminate();
      };
      function abort() {
        dispose();
        reject(signal.reason);
      }
      signal.addEventListener("abort", abort, { once: true });
      worker.onmessage = ({ data }) => {
        if (data.type === "progress") {
          if (progress && running === task) progress.value = data.offset;
          return;
        }
        dispose();
        if (data.type === "result") resolve(data);
        else reject(Object.assign(new Error("JSON operation failed"), { status: data.status, reason: data.reason }));
      };
      worker.onerror = () => {
        dispose();
        reject(Object.assign(new Error("JSON worker failed"), { reason: "retry" }));
      };
      worker.postMessage({ ...args, url: source.href, size });
    });
  }

  function lock(stale) {
    locked = true;
    current = match = initial = root = lastOperation = undefined;
    matchWindow = [];
    transform = {};
    if (tree) delete tree.dataset.jsonInitial;
    if (query) query.value = "";
    if (pathLabel) pathLabel.textContent = "";
    setHidden(action("copy-pointer"), true);
    for (const content of panels) content.replaceChildren();
    if (activity) protectedContent.before(activity);
    protectedContent.replaceChildren();
    protectedContent.hidden = true;
    setHidden(reload, !stale);
    notice(stale ? "This file changed. Reload the artifact to read its current version." : "This file is unavailable.");
    if (stale && reload) {
      reload.focus();
    } else {
      status.tabIndex = -1;
      status.focus();
    }
  }

  // A quiet job, the first expansion, reports only its failure.
  async function run(label, operation, quiet = false) {
    if (locked) return;
    stop();
    lastOperation = () => run(label, operation);
    const running = { controller: new AbortController(), trigger: document.activeElement };
    task = running;
    setHidden(action("retry"), true);
    setHidden(action("cancel"), quiet);
    if (progress && !quiet) {
      progress.hidden = false;
      progress.max = size;
      progress.value = 0;
    }
    panel(mode)?.setAttribute("aria-busy", "true");
    notice(quiet ? "" : label);
    try {
      const result = await operation((args) => workerJob(args, running));
      if (running === task) {
        lastOperation = undefined;
        notice(result || "");
      }
    } catch (error) {
      if (running !== task) return;
      if ([401, 403, 404].includes(error.status) || error.reason === "unavailable") {
        lock(false);
      } else if (error.status === 409 || error.reason === "stale") {
        lock(true);
      } else if (error.reason === "copy-limit") {
        notice("This selection exceeds the 1 MiB copy limit. Download the original or choose a smaller value.");
      } else if (error.reason === "clipboard") {
        notice("Clipboard access failed. Use Download original or select the visible text.");
      } else {
        notice("The file could not be read. Try again.");
        setHidden(action("retry"), false);
      }
    } finally {
      if (running === task) stop();
    }
  }

  // Small files arrive expanded, and so does each further page of them.
  const loadJob = (node, cursor) => ({
    type: size <= openBytes ? "expand" : "children",
    parentStart: node.row.start, parentKind: node.row.kind, cursor,
  });

  function load(node, name, quiet = false) {
    const cursor = name === "more" ? node.page?.next : undefined;
    const append = name === "more" && !node.page?.partial;
    if (loadedCount(root) >= maxLoaded) root = prune(root);
    if (loadedCount(root) >= maxLoaded) {
      renderTree();
      notice("This page is full. Collapse a section, then show more.");
      return;
    }
    run("Loading JSON…", async (job) => {
      const result = await job(loadJob(node, cursor));
      const shown = nodePath(root, node.row.start).at(-1);
      const next = replace(root, addChildren(shown, result, append));
      if (quiet) update(next, undefined, false);
      else update(next, name === "row" ? node.row.start : result.rows[0]?.start ?? node.row.start);
    }, quiet);
  }

  function toggle(node) {
    if (node.page) update(replace(root, { ...node, open: !node.open }), node.row.start);
    else load(node, "row");
  }

  function foldAll() {
    const next = foldAction(root);
    if (next === "load") {
      run("Expanding…", async (job) => {
        update(addChildren(root, await job({ ...loadJob(root), type: "expand" }), false), root.row.start, false);
      });
    } else if (next) {
      update(setAll(root, next === "open"), next === "fold" ? root.row.start : undefined, false);
    }
  }

  function showMatch(result, ordinal) {
    match = { count: result.count, ordinal, offset: result.match?.offset };
    matchWindow = result.matches;
    if (result.match) {
      match.selectedStart = result.match.path.at(-1).start;
      update(reveal(root, result.match.path), match.selectedStart);
    } else {
      renderTree();
    }
    notice(result.count ? `Match ${ordinal.toLocaleString()} of ${result.count.toLocaleString()}.` : "No matches in keys or values.");
    return status.textContent;
  }

  function find(ordinal, reuse = false) {
    const literal = query?.value;
    if (!literal) return;
    if (reuse) {
      const cached = matchWindow.find((item) => item.ordinal === ordinal);
      if (cached) {
        stop();
        showMatch({ count: match.count, match: cached, matches: matchWindow }, ordinal);
        return;
      }
    }
    run("Searching keys and values…", async (job) =>
      showMatch(await job({ type: "find", query: literal, ordinal }), ordinal));
  }

  function renderTransform(cursor, history) {
    run(mode === "formatted" ? "Formatting JSON…" : "Minifying JSON…", async (job) => {
      const result = await job({ type: "view", mode, cursor });
      text.textContent = visible(result.text);
      transform = { cursor, history, next: result.next };
      renderControls();
      return result.next ? (result.withinToken ? "This token continues on the next page." :
        "JSON continues on the next page.") : "End of JSON.";
    });
  }

  function switchView(view) {
    stop();
    lastOperation = undefined;
    setHidden(action("retry"), true);
    notice("");
    mode = view;
    renderControls();
    if (!isTransform(mode)) return;
    text.replaceChildren();
    transform = { cursor: undefined, next: undefined, history: [] };
    renderControls();
    renderTransform(undefined, []);
  }

  function copy(label, args) {
    run("Preparing clipboard…", async (job) => {
      const clipboard = navigator.clipboard;
      if (!clipboard) throw Object.assign(new Error(), { reason: "clipboard" });
      try {
        if (typeof ClipboardItem === "function" && clipboard.write) {
          // Start the write during user activation. Safari also requires the
          // asynchronous data read to be passed as a ClipboardItem promise.
          const text = job(args).then((result) => new Blob([result.text], { type: "text/plain" }));
          const write = clipboard.write([new ClipboardItem({ "text/plain": text })]);
          const [readResult, writeResult] = await Promise.allSettled([text, write]);
          if (readResult.status === "rejected") throw readResult.reason;
          if (writeResult.status === "rejected") throw writeResult.reason;
        } else {
          const result = await job(args);
          await clipboard.writeText(result.text);
        }
      } catch (error) {
        if (error.reason || error.status || error.name === "AbortError") throw error;
        throw Object.assign(new Error(), { reason: "clipboard" });
      }
      return label;
    });
  }

  function activate(item) {
    const start = Number(item.dataset.jsonStart);
    const node = nodePath(root, start).at(-1);
    const name = item.dataset.jsonPart;
    current = { start, part: name };
    if (name !== "row") load(node, name);
    else if (foldable(node.row)) toggle(node);
    else renderTree(true);
  }

  function openOriginal(row) {
    const link = viewLink("original");
    const original = reader.dataset.sourcePage ?? (link instanceof HTMLAnchorElement ? link.href : "");
    if (!original) return;
    const url = new URL(original, location.href);
    const prefix = reader.dataset.offsetField || "offset";
    const offset = row.start === match?.selectedStart ? match.offset : row.keyContinues ? row.keyStart : row.start;
    url.searchParams.set(prefix, offset);
    // An artifact page shows its source over the tree (source-viewer.js).
    if (document.dispatchEvent(new CustomEvent("arto:source", { detail: url.href, cancelable: true }))) location.assign(url);
  }

  function keyHandler(event) {
    const item = event.target.closest('[role="treeitem"]');
    if (!item || event.target !== item || event.metaKey || event.ctrlKey || event.altKey) return;
    const list = items();
    const index = list.indexOf(item);
    const path = nodePath(root, Number(item.dataset.jsonStart));
    const node = item.dataset.jsonPart === "row" ? path.at(-1) : undefined;
    const opened = node?.open && node.page;
    switch (event.key) {
      case "ArrowDown": move(list[index + 1]); break;
      case "ArrowUp": move(list[index - 1]); break;
      case "Home": move(list[0]); break;
      case "End": move(list.at(-1)); break;
      case "ArrowRight":
        if (opened) move(list[index + 1]);
        else if (node && foldable(node.row)) activate(item);
        break;
      case "ArrowLeft": {
        if (opened) { activate(item); break; }
        const parent = path.at(node ? -2 : -1);
        if (parent) move(itemFor({ start: parent.row.start, part: "row" }));
        break;
      }
      case "Enter":
      case " ": activate(item); break;
      default: return;
    }
    event.preventDefault();
  }

  function clickHandler(event) {
    const item = event.target.closest('[role="treeitem"]');
    // Selecting text to copy must not fold the line it ends on.
    if (!item || !getSelection().isCollapsed) return;
    if (event.target.closest(".json-line__continues")) openOriginal(nodePath(root, Number(item.dataset.jsonStart)).at(-1).row);
    else activate(item);
  }

  const handlers = {
    "cancel": () => {
      const trigger = task?.trigger;
      stop();
      lastOperation = undefined;
      notice("Canceled.");
      if (trigger instanceof HTMLElement && document.contains(trigger)) trigger.focus();
    },
    "retry": () => lastOperation?.(),
    "open-original": () => root && openOriginal(selectedPath().at(-1)),
    "fold-all": () => { stop(); foldAll(); },
    "previous-match": () => match?.count && find(match.ordinal === 1 ? match.count : match.ordinal - 1, true),
    "next-match": () => match?.count && find(match.ordinal === match.count ? 1 : match.ordinal + 1, true),
    "previous-page": () => renderTransform(transform.history.at(-1), transform.history.slice(0, -1)),
    "next-page": () => renderTransform(transform.next, [...transform.history, transform.cursor].slice(-maxPageHistory)),
    "first-page": () => renderTransform(undefined, []),
    "copy-view": () => isTransform(mode)
      ? copy("JSON copied.", { type: "view", mode, all: true })
      : copy("Original copied.", { type: "value", start: 0, end: size }),
    "copy-value": () => {
      const row = selectedPath().at(-1);
      if (row) copy("Value copied.", { type: "value", start: row.start, end: row.end });
    },
    "copy-pointer": () => root && copy("Path copied.", { type: "pointer", path: selectedPath() }),
  };

  for (const [name, handler] of Object.entries(handlers)) action(name)?.addEventListener("click", handler);
  for (const link of viewLinks) {
    link.addEventListener("click", (event) => {
      const view = link.dataset.jsonView;
      if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || !panel(view)) return;
      event.preventDefault();
      if (mode !== view) switchView(view);
    });
  }
  tree?.setAttribute("role", "tree");
  tree?.setAttribute("aria-label", "JSON");
  tree?.addEventListener("keydown", keyHandler);
  tree?.addEventListener("click", clickHandler);
  findForm?.addEventListener("submit", (event) => {
    event.preventDefault();
    find(1);
  });
  query?.addEventListener("input", () => {
    if (task) stop();
    match = undefined;
    matchWindow = [];
    renderControls();
    renderTree(false);
    notice("");
  });
  window.addEventListener("pagehide", stop, { signal });
  signal?.addEventListener("abort", stop);
  reader.addEventListener("keydown", (event) => {
    if (event.key === "Escape" && task) handlers.cancel();
  });

  for (const node of reader.querySelectorAll("[data-json-enhance]")) node.inert = false;
  setHidden(action("cancel"), true);
  setHidden(action("retry"), true);
  setHidden(progress, true);
  setHidden(reload, true);
  if (tree) {
    const unpin = pinBelow(tree, reader.querySelector(".file-head"));
    signal?.addEventListener("abort", unpin);
  }
  renderTree();
  renderControls();
  if (mode === "tree" && root?.row.count && size <= openBytes) load(root, "row", true);
}

if (typeof document !== "undefined" && typeof Worker === "function") {
  for (const reader of document.querySelectorAll("[data-json-reader]")) enhanceJSONReader(reader);
}
