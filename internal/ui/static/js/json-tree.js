// The foldable JSON view's state, shared by js/json-reader.js and the React
// reader. Nodes are immutable: a change replaces only the path to it, so both
// renderers can keep every other branch's elements.

/**
 * @typedef {{ offset: number, index: number }} Cursor
 * @typedef {{
 *   kind: "object" | "array" | "number" | "string" | "boolean" | "null",
 *   index: number, entry: number, start: number, end: number, count?: number,
 *   key?: string, keyStart?: number, keyEnd?: number, keyContinues?: boolean,
 *   preview?: string, continues?: boolean,
 * }} Row A value's place in the original bytes, with bounded raw lexemes.
 * @typedef {{ children: Node[], next?: Cursor, partial?: boolean }} Page
 *   The loaded children, in order. A partial page holds one found child.
 * @typedef {{ row: Row, open: boolean, page?: Page }} Node
 * @typedef {{ rows: Row[], next?: Cursor }} Children
 * @typedef {Children & { groups: (Children & { parentStart: number })[] }} Branches
 */

/** Files up to this size open expanded; larger ones load a branch at a time. */
export const openBytes = 1024 * 1024;
/** Values kept in the page. Folded branches make room past it. */
export const maxLoaded = 10_000;

/** @param {Row} row */
export function foldable(row) {
  return Boolean(row.count);
}

/** @param {{ root: Row, rows: Row[], next?: Cursor }} initial @returns {Node} */
export function initialTree({ root, rows, next }) {
  if (!foldable(root)) return { row: root, open: false };
  return { row: root, open: true, page: { children: rows.map((row) => ({ row, open: false })), next } };
}

/**
 * Original value spans are nested and disjoint, even for identical lexemes.
 * @param {Node} root @param {Node} target @returns {Node}
 */
export function replace(root, target) {
  if (root.row.start === target.row.start) return target;
  if (!root.page || !contains(root.row, target.row.start)) return root;
  return { ...root, page: { ...root.page, children: root.page.children.map((child) => replace(child, target)) } };
}

/** @param {Row} row @param {number} start */
export function contains(row, start) {
  return row.start <= start && start < row.end;
}

/**
 * The nodes from root to the value at start, or as far as they are loaded.
 * @param {Node} root @param {number} start
 */
export function nodePath(root, start) {
  const path = [root];
  /** @type {Node | undefined} */
  let node = root;
  while (node && node.row.start !== start) {
    node = node.page?.children.find((child) => contains(child.row, start));
    if (node) path.push(node);
  }
  return path;
}

/**
 * Adds a job's children to a node: after the ones shown when it continued
 * from the node's cursor, or in their place.
 * @param {Node} node @param {Branches} result @param {boolean} append @returns {Node}
 */
export function addChildren(node, result, append) {
  const groups = new Map(result.groups.map((group) => [group.parentStart, group]));
  const shown = new Map(node.page?.children.map((child) => [child.row.start, child]));
  /** @param {Row} row @returns {Node} */
  const fromRow = (row) => {
    const group = groups.get(row.start);
    return group ? { row, open: true, page: { children: group.rows.map(fromRow), next: group.next } } : { row, open: false };
  };
  const added = result.rows.map((row) => {
    const child = shown.get(row.start);
    return child?.page ? child : fromRow(row);
  });
  const before = append && node.page && !node.page.partial ? node.page.children : [];
  return { row: node.row, open: true, page: { children: [...before, ...added], next: result.next } };
}

/** @param {Node} node @param {(node: Node) => void} visit */
function walk(node, visit) {
  visit(node);
  for (const child of node.page?.children ?? []) walk(child, visit);
}

/** @param {Node} root */
export function loadedCount(root) {
  let count = 0;
  walk(root, () => count++);
  return count;
}

/** Drops what folded branches had loaded. @param {Node} node @returns {Node} */
export function prune(node) {
  if (!node.page) return node;
  if (!node.open) return { row: node.row, open: false };
  const children = node.page.children.map(prune);
  return children.every((child, i) => child === node.page?.children[i]) ? node : { ...node, page: { ...node.page, children } };
}

/**
 * Folds or opens everything loaded. Folding keeps the root's own children.
 * @param {Node} root @param {boolean} open @returns {Node}
 */
export function setAll(root, open) {
  /** @param {Node} node @param {boolean} top @returns {Node} */
  const set = (node, top) => {
    if (!node.page) return node;
    const children = node.page.children.map((child) => set(child, false));
    const next = open || top;
    return next === node.open && children.every((child, i) => child === node.page?.children[i])
      ? node : { ...node, open: next, page: { ...node.page, children } };
  };
  return set(root, true);
}

/**
 * What the one fold-everything control does next: "open" or "fold" what is
 * loaded, "load" branches when none are, or nothing.
 * @param {Node} root
 */
export function foldAction(root) {
  if (!root.page) return undefined;
  let open = 0, folded = Number(!root.open), unloaded = 0;
  walk(root, (node) => {
    if (node === root || !foldable(node.row)) return;
    if (!node.page) unloaded++;
    else if (node.open) open++;
    else folded++;
  });
  if (folded) return "open";
  if (open) return "fold";
  return unloaded ? "load" : undefined;
}

/**
 * Opens the way to a found value. A child that is not loaded yet stands alone
 * in its container until its neighbours are asked for.
 * @param {Node} root @param {Row[]} path
 */
export function reveal(root, path) {
  /** @param {Node} node @param {Row[]} rest @returns {Node} */
  const show = (node, [row, ...rest]) => {
    if (!row) return node;
    const children = node.page?.children ?? [];
    if (children.some((child) => child.row.start === row.start))
      return {
        ...node, open: true,
        page: { ...node.page, children: children.map((child) => (child.row.start === row.start ? show(child, rest) : child)) },
      };
    return {
      ...node, open: true,
      page: { children: [show({ row, open: false }, rest)], partial: true, next: { offset: row.entry, index: row.index } },
    };
  };
  return show(root, path.slice(1));
}

/** Whether children before the first one shown can be loaded. @param {Page} page */
export function hasEarlier(page) {
  return Boolean(page.children[0]?.row.index);
}

/** How many of a node's children come after the ones shown. @param {Node} node */
export function remaining(node) {
  return (node.row.count ?? 0) - (node.page?.children.at(-1)?.row.index ?? -1) - 1;
}

/** @param {number} n @param {string} noun */
export function plural(n, noun) {
  return n.toLocaleString("en") + " " + noun + (n === 1 ? "" : "s");
}

/** @param {Row} row */
export function countLabel(row) {
  return plural(row.count ?? 0, row.kind === "object" ? "key" : "item");
}

/** @param {Row} row */
export function brackets(row) {
  return row.kind === "object" ? { open: "{", close: "}" } : { open: "[", close: "]" };
}

/** A JSON Pointer for display, shortened from the root. @param {Row[]} path */
export function pointerLabel(path) {
  const parts = [];
  let length = 0;
  for (const row of path.slice(1).reverse()) {
    if (length >= 512) break;
    let part = String(row.index);
    if (row.keyContinues) part = "…";
    else if (row.key) {
      // Decode one complete key token only. Never parse a numeric value.
      const key = JSON.parse(row.key);
      if (typeof key === "string") part = key.replaceAll("~", "~0").replaceAll("/", "~1");
    }
    parts.push(part);
    length += part.length + 1;
  }
  const label = parts.reverse().join("/").replace(/\p{Cc}/gu, (char) =>
    "\\u" + char.charCodeAt(0).toString(16).padStart(4, "0"));
  return visible((parts.length < path.length - 1 ? "…/" : "/") + label);
}

/** Spells out control and direction marks. @param {string} text */
export function visible(text) {
  return text.replace(/[\u007f-\u009f\u061c\u200e\u200f\u2028-\u202e\u2066-\u2069]/g,
    (char) => "⟦U+" + char.charCodeAt(0).toString(16).toUpperCase().padStart(4, "0") + "⟧");
}

/** Named containers that stay in view while their contents scroll. */
export const maxPins = 4;

/**
 * Keeps pinned lines clear of the toolbar, whose height follows its messages.
 * @param {HTMLElement} tree @param {Element | null | undefined} head
 */
export function pinBelow(tree, head) {
  if (!head || typeof ResizeObserver === "undefined") return () => {};
  const observer = new ResizeObserver(() =>
    tree.style.setProperty("--json-head-h", head.getBoundingClientRect().height + "px"));
  observer.observe(head);
  return () => observer.disconnect();
}
