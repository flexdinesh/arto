const chunkBytes = 256 * 1024;
const copyBytes = 1024 * 1024;
const matchWindow = 64;
const queryUnits = 512;
const levelBlockBytes = 8192;
const levelBlockLines = levelBlockBytes * 2;
const filterPageLines = 12;
const allLevels = 0b1111111;
const readOptions = { cache: "no-store", credentials: "same-origin", mode: "same-origin", redirect: "error" };

class ReadFailure extends Error {
  constructor(reason) {
    super(reason);
    this.reason = reason;
  }
}

async function readChunk(url, start, end, size) {
  const response = await fetch(url, {
    ...readOptions,
    headers: { Range: `bytes=${start}-${end - 1}` },
  });
  return readBytes(response, end - start, response.status === 206 &&
    response.headers.get("Content-Range") === `bytes ${start}-${end - 1}/${size}`);
}

const levelReadBlocks = 16;

async function readLevelBlocks(levelsURL, block, count) {
  const url = new URL(levelsURL);
  url.searchParams.set("block", block);
  if (count > 1) url.searchParams.set("count", count);
  const response = await fetch(url.href, readOptions);
  return readBytes(response, levelBlockBytes * count, response.status === 200);
}

async function readBytes(response, length, valid) {
  const rejected = response.status === 409 ? "stale"
    : response.status === 403 || response.status === 404 ? "unavailable" : "retry";
  if (!valid || !response.body) {
    await response.body?.cancel();
    throw new ReadFailure(rejected);
  }

  const stream = response.body.getReader();
  const bytes = new Uint8Array(length);
  let used = 0;
  try {
    while (true) {
      const { value, done } = await stream.read();
      if (done) break;
      if (value.length > bytes.length - used) throw new ReadFailure("retry");
      bytes.set(value, used);
      used += value.length;
    }
  } finally {
    await stream.cancel();
    stream.releaseLock();
  }
  if (used !== bytes.length) throw new ReadFailure("retry");
  return bytes;
}

function hasLevel(bytes, index, levels) {
  const level = (bytes[index >> 1] >> (4 * (index & 1))) & 15;
  if (level > 6) throw new ReadFailure("retry");
  return (levels & (1 << level)) !== 0;
}

export async function filterFile({ levelsURL, lines, levels, start }, progress) {
  const selected = [];
  let count = 0;
  for (let line = 0; levels && line < lines; line += levelBlockLines * levelReadBlocks) {
    const end = Math.min(line + levelBlockLines * levelReadBlocks, lines);
    const bytes = await readLevelBlocks(levelsURL, line / levelBlockLines, Math.ceil((end - line) / levelBlockLines));
    for (let index = line; index < end; index++) {
      if (!hasLevel(bytes, index - line, levels)) continue;
      if (count >= start && selected.length < filterPageLines) selected.push(index + 1);
      count++;
    }
    progress(end);
  }
  return { count, lines: selected };
}

function advance(cursor, text, begin, end) {
  for (let index = begin; index < end;) {
    const rune = text.codePointAt(index);
    index += rune > 0xffff ? 2 : 1;
    cursor.offset += rune < 0x80 ? 1 : rune < 0x800 ? 2 : rune < 0x10000 ? 3 : 4;
    if (rune === 13 || (rune === 10 && !cursor.afterCR)) cursor.line++;
    if (rune === 13 || rune === 10) cursor.lineOffset = cursor.offset;
    cursor.afterCR = rune === 13;
  }
}

function foldedPattern(query) {
  const escaped = query.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  return new RegExp(escaped, "giu");
}

// Keep a small window of result positions around the requested ordinal. Very
// common queries can match at every byte. Moving outside the window rescans
// the same version with a different ordinal.
export async function findFile({ url, size, query, caseSensitive, ordinal, levelsURL, lines, levels = allLevels }, progress) {
  if (!query || query.length > queryUnits || /[\r\n]/.test(query)) throw new ReadFailure("query");
  const pattern = caseSensitive ? null : foldedPattern(query);
  const decoder = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true });
  const cursor = { offset: 0, line: 1, lineOffset: 0, afterCR: false };
  const matches = [];
  let carry = "";
  let count = 0;
  let first;
  let last;
  let lastLine = 0;
  let chosen = true;
  let levelFirst = -1;
  let levelEnd = -1;
  let levelBytes;

  if (!levels) return { count, first, last, matches };

  for (let start = 0; start < size;) {
    const end = Math.min(start + chunkBytes, size);
    const final = end === size;
    const bytes = await readChunk(url, start, end, size);
    let text = carry + decoder.decode(bytes, { stream: !final });
    if (start === 0 && text.startsWith("\uFEFF")) {
      cursor.offset = 3;
      cursor.lineOffset = 3;
      text = text.slice(1);
    }
    // Unicode case folding may change the UTF-16 width of a code point.
    // Leave enough source to match the whole query across a chunk boundary.
    let safe = final ? text.length : Math.max(0, text.length - query.length * 2);
    if (safe > 0 && text.codePointAt(safe - 1) > 0xffff) safe--;
    let processed = 0;
    let lastEnd = 0;
    let acceptedOffset, acceptedLine, acceptedLength, acceptedLineOffset;
    if (pattern) pattern.lastIndex = 0;
    while (lastEnd < safe) {
      const folded = pattern?.exec(text);
      const index = pattern ? (folded?.index ?? -1) : text.indexOf(query, lastEnd);
      if (index < 0 || index >= safe) break;
      const length = folded ? folded[0].length : query.length;
      advance(cursor, text, processed, index);
      processed = index;
      lastEnd = index + length;
      if (levels !== allLevels && cursor.line !== lastLine) {
        lastLine = cursor.line;
        const line = lastLine - 1;
        const block = Math.floor(line / levelBlockLines);
        if (block < levelFirst || block >= levelEnd) {
          const count = lines ? Math.min(levelReadBlocks, Math.ceil(lines / levelBlockLines) - block) : 1;
          levelBytes = await readLevelBlocks(levelsURL, block, count);
          levelFirst = block;
          levelEnd = block + count;
        }
        chosen = hasLevel(levelBytes, line - levelFirst * levelBlockLines, levels);
      }
      if (!chosen) continue;
      count++;
      acceptedLine = cursor.line;
      acceptedOffset = cursor.offset;
      acceptedLength = length;
      acceptedLineOffset = cursor.lineOffset;
      const keep = count >= ordinal - matchWindow && count <= ordinal + matchWindow;
      if (keep || count === 1) {
        const match = { ordinal: count, line: acceptedLine, offset: acceptedOffset, lineOffset: acceptedLineOffset, length };
        if (keep) matches.push(match);
        first ??= match;
      }
    }
    if (acceptedLine != null) {
      last = { ordinal: count, line: acceptedLine, offset: acceptedOffset, lineOffset: acceptedLineOffset, length: acceptedLength };
    }
    const consumed = Math.max(safe, lastEnd);
    advance(cursor, text, processed, consumed);
    carry = text.slice(consumed);
    progress(end);
    start = end;
  }
  return { count, first, last, matches };
}

export async function copyFile({ url, size, start, end }, progress) {
  if (start < 0 || end < start || end > size || end - start > copyBytes) {
    throw new ReadFailure("copy-limit");
  }
  const bytes = new Uint8Array(end - start);
  for (let offset = start; offset < end;) {
    const next = Math.min(offset + chunkBytes, end);
    bytes.set(await readChunk(url, offset, next, size), offset - start);
    progress(next - start);
    offset = next;
  }
  return bytes;
}

if (typeof self !== "undefined" && typeof Window === "undefined") {
  self.onmessage = async ({ data }) => {
    try {
      const progress = (loaded) => self.postMessage({ progress: loaded });
      if (data.operation === "find") {
        self.postMessage({ result: await findFile(data, progress) });
      } else if (data.operation === "filter") {
        self.postMessage({ result: await filterFile(data, progress) });
      } else if (data.operation === "copy") {
        const bytes = await copyFile(data, progress);
        self.postMessage({ result: bytes }, [bytes.buffer]);
      }
    } catch (error) {
      self.postMessage({ failure: error instanceof ReadFailure ? error.reason : "retry" });
    }
  };
}
