import { CSVBoundaries, CSVParser, formulaRisk } from "./csv-parser.js";

const maxBytes = 25 * 1024 * 1024;
const chunkBytes = 256 * 1024;
const copyBytes = 1024 * 1024;
const previewBytes = 128;
const inspectBytes = 32 * 1024;
const pageRows = 32;
const pageColumns = 12;
const queryUnits = 512;
const minimumProgressRows = 8192;
const noProgress = () => {};
const fetchOptions = { cache: "no-store", credentials: "same-origin", mode: "same-origin", redirect: "error" };
const encoder = new TextEncoder();
const decoder = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true });

class ReadError extends Error {
  constructor(reason = "retry", status = 0) {
    super(reason);
    this.status = status;
  }
}

function rejected(status) {
  if (status === 409) return new ReadError("stale", status);
  if (status === 401 || status === 403 || status === 404 || status === 410) {
    return new ReadError("unavailable", status);
  }
  return new ReadError("retry", status);
}

async function readRange(url, size, start, end) {
  const response = await fetch(url, { ...fetchOptions, headers: { Range: `bytes=${start}-${end - 1}` } });
  if (response.status !== 206 || !response.body ||
      response.headers.get("Content-Range") !== `bytes ${start}-${end - 1}/${size}`) {
    await response.body?.cancel();
    throw rejected(response.status);
  }
  const bytes = new Uint8Array(end - start);
  const reader = response.body.getReader();
  let at = 0;
  try {
    while (true) {
      const { value, done } = await reader.read();
      if (done) break;
      if (value.length > bytes.length - at) throw new ReadError();
      bytes.set(value, at);
      at += value.length;
    }
  } finally {
    await reader.cancel();
    reader.releaseLock();
  }
  if (at !== bytes.length) throw new ReadError();
  return bytes;
}

function index(value, end) {
  if (!Number.isSafeInteger(value) || value < 0 || value >= end) throw new ReadError();
  return value;
}

function pageStart(value, total, count) {
  index(value, Infinity);
  return value < total ? value : Math.max(0, Math.floor((total - 1) / count) * count);
}

function snippet(keys, start, end, budget) {
  let next = Math.min(start + budget, end);
  while (next < end && (keys[next] & 0xc0) === 0x80) next--;
  return { text: decoder.decode(keys.subarray(start, next)), next };
}

function pattern(query) {
  if (typeof query !== "string" || query.length > queryUnits || /[\uD800-\uDFFF]/u.test(query)) {
    throw new ReadError("query");
  }
  if (!query) return null;
  const needle = encoder.encode(query);
  const prefix = new Uint16Array(needle.length);
  for (let i = 1, n = 0; i < needle.length; i++) {
    while (n && needle[i] !== needle[n]) n = prefix[n - 1];
    if (needle[i] === needle[n]) n++;
    prefix[i] = n;
  }
  return { needle, prefix };
}

function contains(keys, start, end, { needle, prefix }) {
  if (end - start < needle.length) return false;
  for (let i = start, matched = 0; i < end; i++) {
    const byte = keys[i];
    while (matched && byte !== needle[matched]) matched = prefix[matched - 1];
    if (byte === needle[matched] && ++matched === needle.length) return true;
  }
  return false;
}

function isDigit(byte) {
  return byte >= 48 && byte <= 57;
}

// Parse plain signed decimal syntax using offsets and digit counts. Comparison
// uses significant digits directly, including beyond Number's exact range.
function decimal(keys, at) {
  const sign = keys[at] === 45 ? -1 : 1;
  if (keys[at] === 43 || keys[at] === 45) at++;
  let point = -1;
  let first = -1;
  let last = -1;
  let digits = 0;
  for (; keys[at] !== 0; at++) {
    const byte = keys[at];
    if (isDigit(byte)) {
      digits++;
      if (byte !== 48) {
        if (first < 0) first = at;
        last = at;
      }
    } else if (byte === 46 && point < 0) {
      point = at;
    } else {
      return null;
    }
  }
  if (!digits) return null;
  if (first < 0) return { sign: 0 };
  if (point < 0) point = at;
  const magnitude = first < point ? point - first : point - first + 1;
  return { sign, first, last, point, magnitude };
}

function decimalOrder(keys, a, b) {
  if (a.sign !== b.sign) return a.sign - b.sign;
  if (!a.sign) return 0;
  if (a.magnitude !== b.magnitude) return (a.magnitude - b.magnitude) * a.sign;
  let left = a.first;
  let right = b.first;
  while (left <= a.last && right <= b.last) {
    const difference = keys[left++] - keys[right++];
    if (difference) return difference * a.sign;
    if (left === a.point) left++;
    if (right === b.point) right++;
  }
  return ((left <= a.last) - (right <= b.last)) * a.sign;
}

function textOrder(keys, left, right) {
  while (keys[left] === keys[right]) {
    if (!keys[left]) return 0;
    left++;
    right++;
  }
  return keys[left] - keys[right];
}

// Sort in place to avoid engine-dependent scratch arrays. Offsets break ties
// in original record order even when the selected direction is descending.
function heapSort(order, compare, progress) {
  function sink(at, end) {
    const value = order[at];
    for (let child = at * 2 + 1; child < end; child = at * 2 + 1) {
      if (child + 1 < end && compare(order[child], order[child + 1]) < 0) child++;
      if (compare(value, order[child]) >= 0) break;
      order[at] = order[child];
      at = child;
    }
    order[at] = value;
  }
  const middle = order.length >>> 1;
  const interval = Math.max(minimumProgressRows, Math.ceil(order.length / 100));
  for (let i = middle - 1; i >= 0; i--) {
    sink(i, order.length);
    if (i % interval === 0) progress(middle - i);
  }
  for (let end = order.length - 1; end > 0; end--) {
    const value = order[end];
    order[end] = order[0];
    order[0] = value;
    sink(0, end);
    if (end % interval === 0) progress(order.length - (end >>> 1));
  }
}

// For a 25 MiB source, cell keys occupy at most 25 MiB + 1 byte. Two
// boundary indexes use ~6.65 MiB together, and the view's trailing/matched
// record index uses at most ~3.33 MiB. The sort permutation uses at most
// 50 MiB (a valid key needs ≥1 byte plus its separator); sorting is in place.
// Input ranges are limited to 256 KiB, inspector output to 32 KiB and TSV
// output to 1 MiB. The decoded keys, packed indexes and permutation are the
// retained data structures.
export class CSVWorker {
  async request(job, progress = noProgress) {
    if (job.type === "init") return this.init(job, progress);
    if (!this.source) throw new ReadError();
    const response = await fetch(this.url, { ...fetchOptions, method: "HEAD" });
    if (response.status !== 200) {
      if ([401, 403, 404, 409, 410].includes(response.status)) this.clear();
      throw rejected(response.status);
    }
    if (job.type === "inspect") return this.inspect(job);
    if (job.type === "view") return this.view(job, progress);
    if (job.type === "page") return this.page(job);
    if (job.type === "copy") return this.copy(job, progress);
    throw new ReadError();
  }

  clear() {
    this.source = null;
    this.selected = null;
    this.sorted = null;
  }

  async init({ url, size }, progress) {
    this.clear();
    if (typeof url !== "string" || !Number.isSafeInteger(size) || size < 1 || size > maxBytes) throw new ReadError();
    const source = new CSVParser(size);
    for (let start = 0; start < size; start += chunkBytes) {
      const end = Math.min(start + chunkBytes, size);
      source.push(await readRange(url, size, start, end));
      progress("load", end, size);
    }
    source.finish();
    this.source = source;
    this.url = url;
    this.hasHeader = true;
    this.matched = source.records.count - 1;
    return { records: source.records.count, columns: source.maxColumns };
  }

  recordStart(row) {
    return row ? this.source.records.select(row - 1) + 1 : 0;
  }

  columnAt(start, end, column) {
    if (!column) return start;
    const { cells } = this.source;
    const ordinal = cells.rank(start) + column;
    if (ordinal > cells.rank(end)) return -1;
    return cells.select(ordinal - 1) + 1;
  }

  view({ hasHeader = true, find = "", filters = [], sort = null, rowStart = 0, columnStart = 0 }, progress) {
    const { keys, records, maxColumns } = this.source;
    if (typeof hasHeader !== "boolean") throw new ReadError();
    const first = Number(hasHeader);
    const query = pattern(find);
    const checks = [];
    for (const { column, query } of filters) {
      index(column, maxColumns);
      const match = pattern(query);
      if (match) checks.push({ column, match });
    }
    if (sort) {
      index(sort.column, maxColumns);
      if (!["text", "numeric"].includes(sort.mode) || !["asc", "desc"].includes(sort.direction)) throw new ReadError();
    }

    this.hasHeader = hasHeader;
    this.selected = null;
    this.sorted = null;
    const total = records.count - first;
    this.matched = total;
    if (!query && !checks.length && !sort) return this.page({ rowStart, columnStart });

    const selected = new CSVBoundaries(records.count);
    const interval = Math.max(minimumProgressRows, Math.ceil(total / 100));
    const keyCount = sort ? Math.min(total, Math.floor((records.select(records.count - 1) + 1) / 2)) : 0;
    const order = new Uint32Array(keyCount);
    const numeric = sort?.mode === "numeric";
    const direction = sort?.direction === "desc" ? -1 : 1;
    const compare = (a, b) => {
      // One-byte numeric keys are digits. Dense sheets often contain only
      // these values, and can compare them without parsing decimal parts.
      const value = !numeric || (!keys[a + 1] && !keys[b + 1])
        ? textOrder(keys, a, b)
        : decimalOrder(keys, decimal(keys, a), decimal(keys, b));
      return direction * value || a - b;
    };
    let sorted = 0;
    let monotonic = true;
    let start = this.recordStart(first);
    for (let row = first; row < records.count; row++) {
      const end = records.next(start);
      let matches = true;
      for (const { column, match } of checks) {
        const at = this.columnAt(start, end, column);
        if (at < 0 || !contains(keys, at, keys.indexOf(0, at), match)) {
          matches = false;
          break;
        }
      }
      if (matches && query) {
        matches = false;
        for (let at = start; at <= end;) {
          const cellEnd = keys.indexOf(0, at);
          if (contains(keys, at, cellEnd, query)) {
            matches = true;
            break;
          }
          at = cellEnd + 1;
        }
      }
      if (matches) {
        const key = sort ? this.columnAt(start, end, sort.column) : -1;
        if (key >= 0 && keys[key] && (!numeric || decimal(keys, key))) {
          if (monotonic && sorted && compare(order[sorted - 1], key) > 0) monotonic = false;
          order[sorted++] = key;
        } else {
          selected.add(row);
        }
      }
      if ((row - first + 1) % interval === 0) progress("filter", row - first + 1, total);
      start = end + 1;
    }
    progress("filter", total, total);
    if (!monotonic) {
      progress("sort", 0, sorted);
      heapSort(order.subarray(0, sorted), compare, (loaded) => progress("sort", loaded, sorted));
      progress("sort", sorted, sorted);
    }
    selected.finish();
    this.selected = selected;
    this.sorted = order.subarray(0, sorted);
    this.matched = selected.count + sorted;
    return this.page({ rowStart, columnStart });
  }

  viewRecord(row) {
    if (!this.selected) return row + Number(this.hasHeader);
    if (row < this.sorted.length) return this.source.records.rank(this.sorted[row]);
    return this.selected.select(row - this.sorted.length);
  }

  page({ rowStart = 0, columnStart = 0 }) {
    const { records, maxColumns: columns } = this.source;
    rowStart = pageStart(rowStart, this.matched, pageRows);
    columnStart = pageStart(columnStart, columns, pageColumns);
    const cellPage = (row) => {
      const { keys } = this.source;
      const end = records.select(row);
      let at = this.columnAt(this.recordStart(row), end, columnStart);
      const cells = [];
      for (let column = columnStart; column < Math.min(columnStart + pageColumns, columns); column++) {
        if (at < 0 || at > end) {
          cells.push(null);
        } else {
          const cellEnd = keys.indexOf(0, at);
          const { text, next } = snippet(keys, at, cellEnd, previewBytes);
          cells.push({ text, more: next < cellEnd });
          at = cellEnd + 1;
        }
      }
      return cells;
    };
    const rows = [];
    for (let row = rowStart; row < Math.min(rowStart + pageRows, this.matched); row++) {
      const record = this.viewRecord(row);
      rows.push({ record: record + 1, cells: cellPage(record) });
    }
    return {
      records: records.count, total: records.count - Number(this.hasHeader), matched: this.matched,
      columns, hasHeader: this.hasHeader, rowStart, columnStart, rows,
      headers: this.hasHeader ? cellPage(0) : null,
    };
  }

  inspect({ record, column, offset = 0 }) {
    const { keys, records, maxColumns } = this.source;
    const row = index(record - 1, records.count);
    const cell = this.columnAt(this.recordStart(row), records.select(row), index(column, maxColumns));
    if (cell < 0) return null;
    const end = keys.indexOf(0, cell);
    const start = cell + index(offset, end - cell + 1);
    if ((keys[start] & 0xc0) === 0x80) throw new ReadError();
    const { text, next } = snippet(keys, start, end, inspectBytes);
    return { text, more: next < end, nextOffset: next < end ? next - cell : null };
  }

  copy({ rowStart, rowEnd, columnStart, columnEnd }, progress) {
    const { keys, records, maxColumns } = this.source;
    index(rowStart, this.matched);
    index(rowEnd, this.matched);
    index(columnStart, maxColumns);
    index(columnEnd, maxColumns);
    if (rowEnd < rowStart || columnEnd < columnStart) throw new ReadError();
    const height = rowEnd - rowStart + 1;
    const width = columnEnd - columnStart + 1;
    if (height * width - 1 > copyBytes) throw new ReadError("copy-limit");
    const bytes = new Uint8Array(copyBytes);
    let used = 0;
    let risk = false;
    function write(byte) {
      if (used === bytes.length) throw new ReadError("copy-limit");
      bytes[used++] = byte;
    }
    for (let row = rowStart; row <= rowEnd; row++) {
      if (row > rowStart) write(10);
      const record = this.viewRecord(row);
      const end = records.select(record);
      let cell = this.columnAt(this.recordStart(record), end, columnStart);
      for (let column = columnStart; column <= columnEnd; column++) {
        if (column > columnStart) write(9);
        if (cell < 0 || cell > end) continue;
        const cellEnd = keys.indexOf(0, cell);
        if (cellEnd - cell > bytes.length - used) throw new ReadError("copy-limit");
        risk ||= formulaRisk(keys, cell, cellEnd);
        let quoted = false;
        let quotes = 0;
        for (let i = cell; i < cellEnd; i++) {
          const byte = keys[i];
          if (byte === 34) quotes++;
          if (byte === 34 || byte === 9 || byte === 13 || byte === 10) quoted = true;
        }
        if (cellEnd - cell + quotes + (quoted ? 2 : 0) > bytes.length - used) throw new ReadError("copy-limit");
        if (quoted) write(34);
        if (quotes) {
          while (cell < cellEnd) {
            const byte = keys[cell++];
            write(byte);
            if (byte === 34) write(34);
          }
        } else {
          bytes.set(keys.subarray(cell, cellEnd), used);
          used += cellEnd - cell;
        }
        if (quoted) write(34);
        cell = cellEnd + 1;
      }
      if ((row - rowStart + 1) % minimumProgressRows === 0) progress("copy", row - rowStart + 1, height);
    }
    progress("copy", height, height);
    return { text: decoder.decode(bytes.subarray(0, used)), risk };
  }
}

if (typeof self !== "undefined" && typeof Window === "undefined") {
  const worker = new CSVWorker();
  let processing = false;
  self.onmessage = async ({ data }) => {
    const { id } = data;
    if (processing) {
      self.postMessage({ id, type: "error", reason: "retry", status: 0 });
      return;
    }
    processing = true;
    try {
      const progress = (phase, loaded, total) => self.postMessage({ id, type: "progress", phase, loaded, total });
      self.postMessage({ id, type: "result", result: await worker.request(data, progress) });
    } catch (error) {
      const known = error instanceof ReadError;
      self.postMessage({ id, type: "error", reason: known ? error.message : "retry", status: known ? error.status : 0 });
    } finally {
      processing = false;
    }
  };
}
