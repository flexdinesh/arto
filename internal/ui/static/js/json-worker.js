const chunkBytes = 256 * 1024;
const copyBytes = 1024 * 1024;
const pageBytes = 32 * 1024;
const pageLines = 200;
const childLimit = 200;
const nestedLimit = 2000;
const previewBytes = 2048;
const matchRadius = 8;
const depthLimit = 256;
const decoder = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true });
const readOptions = { cache: "no-store", credentials: "same-origin", mode: "same-origin", redirect: "error" };

// A read retains one range plus at most 11 seam bytes. Tree batches retain
// up to 200 children and 2,000 values below them, and Find retains at most 17
// paths of 257 rows each. A row holds offsets and at most 2 KiB of original
// bytes per key or value preview.
// Clipboard output is limited to 1 MiB of UTF-8, including escaped pointers.
class ReadError extends Error {
  constructor(reason = "retry", status = 0) {
    super(reason);
    this.status = status;
  }
}

async function range(url, size, start, end) {
  const response = await fetch(url, { ...readOptions, headers: { Range: "bytes=" + start + "-" + (end - 1) } });
  if (response.status !== 206 || !response.body ||
      response.headers.get("Content-Range") !== "bytes " + start + "-" + (end - 1) + "/" + size) {
    await response.body?.cancel();
    throw new ReadError("retry", response.status);
  }
  const stream = response.body.getReader();
  const bytes = new Uint8Array(end - start);
  let used = 0;
  try {
    while (true) {
      const { done, value } = await stream.read();
      if (done) break;
      if (used + value.length > bytes.length) throw new ReadError();
      bytes.set(value, used);
      used += value.length;
    }
  } finally {
    await stream.cancel();
    stream.releaseLock();
  }
  if (used !== bytes.length) throw new ReadError();
  return bytes;
}

class Source {
  constructor({ url, size }, progress, offset = 0) {
    if (!Number.isSafeInteger(size) || size < 1 || size > 25 * 1024 * 1024 ||
        !Number.isSafeInteger(offset) || offset < 0 || offset > size) throw new ReadError();
    this.url = url;
    this.size = size;
    this.progress = progress;
    this.base = offset;
    this.at = 0;
    this.bytes = new Uint8Array(0);
    this.preview = new Uint8Array(previewBytes);
  }

  get offset() { return this.base + this.at; }
  get remaining() { return this.bytes.length - this.at; }
  get byte() { return this.bytes[this.at]; }

  async fill() {
    const start = this.base + this.bytes.length;
    if (start >= this.size) return;
    const end = Math.min(start + chunkBytes, this.size);
    const next = await range(this.url, this.size, start, end);
    this.base = this.offset;
    if (this.remaining) {
      const joined = new Uint8Array(this.remaining + next.length);
      joined.set(this.bytes.subarray(this.at));
      joined.set(next, this.remaining);
      this.bytes = joined;
    } else {
      this.bytes = next;
    }
    this.at = 0;
    this.progress(end, this.size);
  }

  async whitespace() {
    while (this.offset < this.size) {
      if (!this.remaining) await this.fill();
      if (!whitespace(this.byte)) return;
      this.at++;
    }
  }

  async seek(offset) {
    if (!Number.isSafeInteger(offset) || offset < 0 || offset >= this.size) throw new ReadError();
    if (offset < this.base || offset >= this.base + this.bytes.length) {
      this.base = offset;
      this.at = 0;
      this.bytes = new Uint8Array(0);
      await this.fill();
    } else {
      this.at = offset - this.base;
    }
  }

  async start() {
    if (!this.remaining) await this.fill();
    if (this.offset === 0 && this.byte === 0xef && this.bytes[1] === 0xbb && this.bytes[2] === 0xbf) this.at += 3;
    await this.whitespace();
  }
}

function whitespace(byte) {
  return byte === 32 || byte === 9 || byte === 13 || byte === 10;
}

function width(byte) {
  if (byte < 0x80) return 1;
  if (byte < 0xe0) return 2;
  if (byte < 0xf0) return 3;
  return 4;
}

function kind(byte) {
  if (byte === 123) return "object";
  if (byte === 91) return "array";
  if (byte === 34) return "string";
  if (byte === 102 || byte === 116) return "boolean";
  if (byte === 110) return "null";
  if (byte === 45 || byte >= 48 && byte <= 57) return "number";
  throw new ReadError();
}

const escapes = { 34: '"', 47: "/", 92: "\\", 98: "\b", 102: "\f", 110: "\n", 114: "\r", 116: "\t" };

function hex(bytes, at) {
  let n = 0;
  for (let i = 0; i < 4; i++) {
    const c = bytes[at + i];
    n = n * 16 + (c < 58 ? c - 48 : (c | 32) - 87);
  }
  return n;
}

// Traverse a prevalidated scalar. Keep only bounded raw previews or the
// overlap a literal matcher needs across source ranges and decoded escapes.
async function scalar(source, quoted, preview, match, onlyMatches = false) {
  const start = source.offset;
  const capture = preview ? source.preview : null;
  let retained = 0;
  let truncated = false;
  let found = false;

  function observe(rune, offset) {
    if (match(rune, offset)) found = true;
  }

  function result() {
    const text = capture && (!onlyMatches || found) ? decoder.decode(capture.subarray(0, retained)) : undefined;
    return { text, truncated, found, end: source.offset };
  }

  function take(n) {
    if (source.remaining < n) throw new ReadError();
    if (capture && !truncated) {
      if (retained + n > capture.length) truncated = true;
      else {
        for (let i = 0; i < n; i++) capture[retained++] = source.bytes[source.at + i];
      }
    }
    source.at += n;
  }

  if (quoted) take(1);
  while (source.offset < source.size) {
    if (!source.remaining) await source.fill();
    const byte = source.byte;
    if (!quoted && (whitespace(byte) || byte === 44 || byte === 93 || byte === 125)) break;
    if (quoted && byte === 34) {
      take(1);
      return result();
    }
    const offset = source.offset;
    if (quoted && byte === 92) {
      if (source.remaining < 12) await source.fill();
      const { bytes, at } = source;
      const escape = bytes[at + 1];
      if (escape === 117) {
        let point = hex(bytes, at + 2);
        let units = 6;
        if (point >= 0xd800 && point <= 0xdbff) {
          point = 0x10000 + (point - 0xd800) * 1024 + hex(bytes, at + 8) - 0xdc00;
          units = 12;
        }
        if (match) observe(String.fromCodePoint(point), offset);
        take(units);
      } else {
        if (!Object.hasOwn(escapes, escape)) throw new ReadError();
        if (match) observe(escapes[escape], offset);
        take(2);
      }
    } else {
      const n = width(byte);
      if (source.remaining < n) await source.fill();
      if (match) {
        const rune = n === 1 ? String.fromCharCode(byte) : decoder.decode(source.bytes.subarray(source.at, source.at + n));
        observe(rune, offset);
      }
      take(n);
    }
  }
  if (quoted || source.offset === start) throw new ReadError();
  return result();
}

function container(node) {
  return node.kind === "array" || node.kind === "object";
}

async function member(source, parent, index, path, { matcher, collect } = {}) {
  const node = {
    index, entry: source.offset,
    parentStart: parent?.start, parentKind: parent?.kind,
  };
  const shown = Boolean(collect?.(node, parent));
  path.push(node);
  let keyMatched = false;
  if (parent?.kind === "object") {
    if (source.byte !== 34) throw new ReadError();
    node.keyStart = source.offset;
    const key = await scalar(source, true, shown || Boolean(matcher), matcher?.(path, "key"));
    node.keyEnd = key.end;
    keyMatched = key.found;
    if (key.text !== undefined) {
      node.key = key.text;
      node.keyContinues = key.truncated;
    }
    await source.whitespace();
    if (source.byte !== 58) throw new ReadError();
    source.at++;
    await source.whitespace();
  }
  node.start = source.offset;
  node.kind = kind(source.byte);
  if (container(node)) {
    if (path.length > depthLimit) throw new ReadError();
    source.at++;
    await source.whitespace();
    let count = 0;
    const close = node.kind === "object" ? 125 : 93;
    while (source.byte !== close) {
      await member(source, node, count++, path, { matcher, collect: shown ? collect : undefined });
      await source.whitespace();
      if (source.byte === close) break;
      if (source.byte !== 44) throw new ReadError();
      source.at++;
      await source.whitespace();
    }
    source.at++;
    node.count = count;
  } else {
    const showValue = shown || keyMatched;
    const scalarValue = await scalar(
      source, node.kind === "string", showValue || Boolean(matcher), matcher?.(path, "value"), !showValue,
    );
    if (scalarValue.text !== undefined) {
      node.preview = scalarValue.text;
      node.continues = scalarValue.truncated;
    }
  }
  node.end = source.offset;
  path.pop();
  return node;
}

async function childrenPage(job, progress, limit) {
  const { parentKind, parentStart, cursor } = job;
  if (!["object", "array"].includes(parentKind) || !Number.isSafeInteger(parentStart)) throw new ReadError();
  const source = new Source(job, progress, cursor?.offset ?? parentStart);
  await source.whitespace();
  if (!cursor) {
    if (kind(source.byte) !== parentKind) throw new ReadError();
    source.at++;
    await source.whitespace();
  }
  const parent = { kind: parentKind, start: parentStart };
  const close = parentKind === "object" ? 125 : 93;
  const rows = [];
  const groups = new Map();
  let used = 0;
  // The parent's own children always show. The limit holds back only what is
  // below them: a container it leaves out has no group and stays folded.
  const collect = (node, owner) => {
    if (owner === parent) {
      rows.push(node);
      return true;
    }
    let group = groups.get(owner.start);
    if (!group && used < limit) {
      group = { parentStart: owner.start, rows: [] };
      groups.set(owner.start, group);
    }
    if (!group) return false;
    if (used >= limit || group.rows.length === childLimit) {
      group.next ??= { offset: node.entry, index: node.index };
      return false;
    }
    group.rows.push(node);
    used++;
    return true;
  };
  let index = cursor?.index ?? 0;
  while (source.byte !== close && rows.length < childLimit) {
    await member(source, parent, index++, [], { collect });
    await source.whitespace();
    if (source.byte === close) break;
    if (source.byte !== 44) throw new ReadError();
    source.at++;
    await source.whitespace();
  }
  const next = source.byte === close ? undefined : { offset: source.offset, index };
  return { rows, next, groups: [...groups.values()] };
}

export function children(job, progress) {
  return childrenPage(job, progress, 0);
}

export function expand(job, progress) {
  return childrenPage(job, progress, Math.max(0, Math.min(job.limit ?? nestedLimit, nestedLimit)));
}

function prefixTable(needle) {
  const table = new Uint16Array(needle.length);
  for (let i = 1; i < needle.length; i++) {
    let prefix = table[i - 1];
    while (prefix && needle[i] !== needle[prefix]) prefix = table[prefix - 1];
    if (needle[i] === needle[prefix]) prefix++;
    table[i] = prefix;
  }
  return table;
}

export async function find(job, progress) {
  if (!job.query || job.query.length > 512) throw new ReadError("query");
  const needle = Array.from(job.query);
  const table = prefixTable(needle);
  const offsets = new Uint32Array(needle.length);
  const matches = [];
  const ordinal = job.ordinal ?? 1;
  let count = 0;
  const matcher = (path, part) => {
    let length = 0;
    let cursor = 0;
    return (rune, offset) => {
      offsets[cursor] = offset;
      cursor = (cursor + 1) % offsets.length;
      while (length && rune !== needle[length]) length = table[length - 1];
      if (rune === needle[length]) length++;
      if (length !== needle.length) return;
      count++;
      if (Math.abs(count - ordinal) <= matchRadius) {
        matches.push({ ordinal: count, offset: offsets[cursor], part, path: path.slice() });
        length = table[length - 1];
        return true;
      }
      length = table[length - 1];
    };
  };

  const source = new Source(job, progress);
  await source.start();
  await member(source, null, 0, [], { matcher });
  await source.whitespace();
  if (source.offset !== source.size) throw new ReadError();
  return { count, matches, match: matches.find((item) => item.ordinal === ordinal) };
}

// A transformed page cursor keeps lexical state so long tokens and deep
// indentation can continue without rescanning or allocating the full output.
export async function view(job, progress) {
  const { mode, all, cursor } = job;
  if (mode !== "formatted" && mode !== "minified") throw new ReadError();
  const formatted = mode === "formatted";
  const source = new Source(job, progress, cursor?.offset ?? 0);
  if (!cursor) await source.start();
  let { depth = 0, previous = 0, quoted = false, escaped = false, bare = false } = cursor || {};
  const output = new Uint8Array(all ? copyBytes : pageBytes);
  let used = 0;
  let lines = 1;
  while (source.offset < source.size) {
    if (!source.remaining) await source.fill();
    const byte = source.byte;
    if (!quoted && whitespace(byte)) {
      source.at++;
      bare = false;
      continue;
    }
    const n = width(byte);
    if (source.remaining < n) await source.fill();
    const opening = byte === 123 || byte === 91;
    const closing = byte === 125 || byte === 93;
    const previousOpening = previous === 123 || previous === 91;
    const newline = formatted && !quoted && (previous === 44 || (previousOpening && !closing) || (closing && !previousOpening));
    const space = formatted && !quoted && previous === 58;
    const indent = newline ? Math.max(0, depth - Number(closing)) * 2 : 0;
    const prefix = Number(newline || space) + indent;
    if (used + prefix + n > output.length || (!all && newline && lines >= pageLines)) {
      if (all) throw new ReadError("copy-limit");
      return {
        text: decoder.decode(output.subarray(0, used)),
        next: { offset: source.offset, depth, previous, quoted, escaped, bare },
        withinToken: quoted || bare && !closing && byte !== 44,
      };
    }
    if (newline) {
      output[used++] = 10;
      output.fill(32, used, used + indent);
      used += indent;
      lines++;
    } else if (space) output[used++] = 32;
    output.set(source.bytes.subarray(source.at, source.at + n), used);
    used += n;
    source.at += n;
    if (quoted) {
      if (!escaped && byte === 34) quoted = false;
      escaped = !escaped && byte === 92;
    } else {
      if (opening) depth++;
      if (closing) depth--;
      quoted = byte === 34;
      bare = !(opening || closing || quoted || byte === 44 || byte === 58);
      previous = byte;
    }
  }
  return { text: decoder.decode(output.subarray(0, used)) };
}

async function readValue(job, progress, start, end) {
  if (!Number.isSafeInteger(start) || !Number.isSafeInteger(end) ||
      start < 0 || end < start || end > job.size) throw new ReadError();
  if (end - start > copyBytes) throw new ReadError("copy-limit");
  const bytes = new Uint8Array(end - start);
  for (let at = start; at < end;) {
    const next = Math.min(at + chunkBytes, end);
    bytes.set(await range(job.url, job.size, at, next), at - start);
    progress(next, job.size);
    at = next;
  }
  return decoder.decode(bytes);
}

export async function value(job, progress) {
  let { start, end } = job;
  if (end == null) {
    const source = new Source(job, progress, start);
    await source.start();
    const root = await member(source, null, 0, []);
    start = root.start;
    end = root.end;
  }
  return { text: await readValue(job, progress, start, end) };
}

export async function pointer(job, progress) {
  const source = new Source(job, progress);
  await source.seek(job.path[0]?.start ?? 0);
  const parts = [];
  let size = 0;
  for (const node of job.path.slice(1)) {
    size++;
    if (node.keyStart != null) {
      await source.seek(node.keyStart);
      let segment = "";
      await scalar(source, true, false, (rune) => {
        if (rune === "~" || rune === "/") {
          segment += rune === "~" ? "~0" : "~1";
          size += 2;
        } else {
          segment += rune;
          const point = rune.codePointAt(0);
          size += point < 0x80 ? 1 : point < 0x800 ? 2 : point < 0x10000 ? 3 : 4;
        }
        if (size > copyBytes) throw new ReadError("copy-limit");
      });
      parts.push(segment);
    } else {
      const segment = String(node.index);
      size += segment.length;
      parts.push(segment);
    }
    if (size > copyBytes) throw new ReadError("copy-limit");
  }
  return { text: parts.length ? "/" + parts.join("/") : "" };
}

const operations = { children, expand, find, view, value, pointer };

if (typeof self !== "undefined" && typeof Window === "undefined") {
  self.onmessage = async ({ data }) => {
    try {
      if (!Object.hasOwn(operations, data.type)) throw new ReadError();
      const progress = (offset, size) => self.postMessage({ type: "progress", offset, size });
      self.postMessage({ type: "result", ...await operations[data.type](data, progress) });
    } catch (error) {
      const known = error instanceof ReadError;
      self.postMessage({ type: "error", status: known ? error.status : 0, reason: known ? error.message : "retry" });
    }
  };
}
