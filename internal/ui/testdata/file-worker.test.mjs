import assert from "node:assert/strict";
import { test } from "node:test";
import { logPreview } from "../static/js/file-reader.js";
import { copyFile, filterFile, findFile } from "../static/js/file-worker.js";

const sourceURL = "https://arto.test/_/files/artifact/2/original";
const levelsURL = "https://arto.test/_/files/artifact/2/levels";
const blockLines = 16384;
const chunk = 256 * 1024;
const encoder = new TextEncoder();

function sourceFixture(t, source, blocks, levelReads = []) {
  const reads = [];
  t.mock.method(globalThis, "fetch", async (url, options) => {
    assert.equal(options.cache, "no-store");
    assert.equal(options.redirect, "error");
    if (url.startsWith(levelsURL)) {
      const params = new URL(url).searchParams;
      const block = Number(params.get("block"));
      const count = Number(params.get("count") ?? 1);
      assert.equal(options.credentials, "same-origin");
      assert(!options.headers);
      assert(block >= 0 && block + count <= blocks.length && count <= 16);
      levelReads.push([block, count]);
      return new Response(Buffer.concat(blocks.slice(block, block + count)));
    }
    assert.equal(url, sourceURL);
    const [, first, last] = /^bytes=(\d+)-(\d+)$/.exec(options.headers.Range);
    const start = Number(first);
    const end = Number(last) + 1;
    assert(end > start && end <= source.length && end - start <= chunk);
    reads.push([start, end]);
    return new Response(source.subarray(start, end), {
      status: 206,
      headers: { "Content-Range": `bytes ${start}-${end - 1}/${source.length}` },
    });
  });
  return reads;
}

function packedLevels(blockCount, entries) {
  const blocks = Array.from({ length: blockCount }, () => new Uint8Array(blockLines / 2));
  for (const [line, level] of entries) {
    const block = Math.floor((line - 1) / blockLines);
    const index = (line - 1) % blockLines;
    blocks[block][index >> 1] |= level << (4 * (index & 1));
  }
  return blocks;
}

test("find preserves original positions across UTF-8 and CRLF range boundaries", async (t) => {
  const prefix = "\uFEFF" + "a".repeat(chunk - 5);
  const first = "K[+]🧪";
  const fill = "z".repeat(2 * chunk - Buffer.byteLength(prefix + first) - 1);
  const text = prefix + first + fill + "\r\n\r\n" + "k[+]🧪";
  const bytes = encoder.encode(text);
  const reads = sourceFixture(t, bytes);
  const progress = [];
  const result = await findFile({
    url: sourceURL, size: bytes.length, query: "k[+]🧪", caseSensitive: false, ordinal: 2,
  }, (count) => progress.push(count));
  assert.deepEqual(reads, [[0, chunk], [chunk, 2 * chunk], [2 * chunk, bytes.length]]);
  assert.deepEqual(progress, [chunk, 2 * chunk, bytes.length]);
  assert.deepEqual(result.matches, [
    { ordinal: 1, line: 1, offset: Buffer.byteLength(prefix), lineOffset: 3, length: first.length },
    { ordinal: 2, line: 3, offset: bytes.length - Buffer.byteLength("k[+]🧪"), lineOffset: bytes.length - Buffer.byteLength("k[+]🧪"), length: first.length },
  ]);
  assert.equal(result.count, 2);

  const exact = await findFile({
    url: sourceURL, size: bytes.length, query: "k[+]🧪", caseSensitive: true, ordinal: 1,
  }, () => {});
  assert.equal(exact.count, 1);
  assert.equal(exact.first.line, 3);
});

test("find scans to the last byte with a bounded result window", async (t) => {
  const size = 25 * 1024 * 1024;
  const bytes = new Uint8Array(size).fill("X".charCodeAt(0));
  bytes[size - 2] = 10;
  const reads = sourceFixture(t, bytes);
  const result = await findFile({
    url: sourceURL, size, query: "X", caseSensitive: true, ordinal: size - 1,
  }, () => {});
  assert.equal(reads.length, 100);
  assert.deepEqual(reads.at(-1), [size - chunk, size]);
  assert.equal(result.count, size - 1);
  assert.equal(result.matches.length, 65);
  assert.deepEqual(result.last, { ordinal: size - 1, line: 2, offset: size - 1, lineOffset: size - 1, length: 1 });
});

test("copy returns original bytes and rejects oversized requests before fetching", async (t) => {
  const bytes = encoder.encode("\uFEFF<p>text\r\n\r\t" + "é".repeat(chunk) + "\u001b");
  const reads = sourceFixture(t, bytes);
  const original = await copyFile({ url: sourceURL, size: bytes.length, start: 0, end: bytes.length }, () => {});
  assert.deepEqual(original, bytes);
  await assert.rejects(copyFile({ url: sourceURL, size: 1024 * 1024 + 1, start: 0, end: 1024 * 1024 + 1 }, () => {}),
    { message: "copy-limit" });
  assert.equal(reads.length, 3);
});

test("find and copy stop on denied, stale, and malformed range responses", async (t) => {
  const mock = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 404 }));
  const args = { url: sourceURL, size: 1, query: "a", caseSensitive: false, ordinal: 1 };
  await assert.rejects(findFile(args, () => {}), { message: "unavailable" });
  mock.mock.mockImplementation(async () => new Response(null, { status: 409 }));
  await assert.rejects(copyFile({ ...args, start: 0, end: 1 }, () => {}), { message: "stale" });
  mock.mock.mockImplementation(async () => new Response("a", { status: 206, headers: { "Content-Range": "bytes 1-1/2" } }));
  await assert.rejects(findFile(args, () => {}), { message: "retry" });
  assert.equal(mock.mock.callCount(), 3);
});

test("log filter scans all blocks and retains only the requested 12 source lines", async (t) => {
  const hits = Array.from({ length: 30 }, (_, index) => index * 2 + 2);
  hits.push(blockLines, blockLines + 1, blockLines + 3);
  const lines = blockLines + 3;
  const blocks = packedLevels(2, [...hits.map((line) => [line, 5]), [1, 4], [lines + 1, 5]]);
  const levelReads = [];
  const sourceReads = sourceFixture(t, new Uint8Array(), blocks, levelReads);
  const progress = [];
  const args = { levelsURL, lines, levels: 1 << 5 };
  const middle = await filterFile({ ...args, start: 12 }, (loaded) => progress.push(loaded));
  assert.deepEqual(middle, { count: hits.length, lines: hits.slice(12, 24) });
  assert.deepEqual(progress, [lines]);
  const end = await filterFile({ ...args, start: 24 }, () => {});
  assert.deepEqual(end, { count: hits.length, lines: hits.slice(24) });
  const unknown = await filterFile({ ...args, levels: 1, start: lines - hits.length - 3 }, () => {});
  assert.deepEqual(unknown, { count: lines - hits.length - 1, lines: [blockLines - 1, blockLines + 2] });
  assert.deepEqual(await filterFile({ ...args, levels: 0, start: 0 }, () => {}), { count: 0, lines: [] });
  assert.deepEqual(levelReads, [[0, 2], [0, 2], [0, 2]]);
  assert.deepEqual(sourceReads, []);
});

test("log find counts occurrences only on selected levels and preserves raw offsets", async (t) => {
  const prefix = "\uFEFFINFO skip ME\r\nERROR " + "x".repeat(chunk - 2 - Buffer.byteLength("\uFEFFINFO skip ME\r\nERROR "));
  const middle = "skip me\r" + "\n".repeat(blockLines - 2) + "WARN skip me\r\n";
  const tail = "ERROR skip me skip me\r\nINFO skip me";
  const bytes = encoder.encode(prefix + middle + tail);
  const blocks = packedLevels(2, [[1, 3], [2, 5], [blockLines, 4], [blockLines + 1, 5], [blockLines + 2, 3]]);
  const levelReads = [];
  sourceFixture(t, bytes, blocks, levelReads);
  const result = await findFile({
    url: sourceURL, size: bytes.length, query: "skip me", caseSensitive: false, ordinal: 2,
    levelsURL, levels: 1 << 5,
  }, () => {});
  const lastLineOffset = Buffer.byteLength(prefix + middle);
  assert.equal(result.count, 3);
  assert.deepEqual(result.matches.map(({ line, offset }) => [line, offset]), [
    [2, chunk - 2], [blockLines + 1, lastLineOffset + 6], [blockLines + 1, lastLineOffset + 14],
  ]);
  assert.deepEqual(result.last, { ordinal: 3, line: blockLines + 1, offset: lastLineOffset + 14, lineOffset: lastLineOffset, length: 7 });
  assert.deepEqual(levelReads, [[0, 1], [1, 1]]);
});

test("log level operations fail on denied, stale, and malformed blocks", async (t) => {
  const mock = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 403 }));
  const args = { levelsURL, lines: 1, levels: 1, start: 0 };
  await assert.rejects(filterFile(args, () => {}), { message: "unavailable" });
  mock.mock.mockImplementation(async () => new Response(null, { status: 409 }));
  await assert.rejects(filterFile(args, () => {}), { message: "stale" });
  for (const bytes of [new Uint8Array(8191), new Uint8Array(8193), new Uint8Array(8192).fill(7)]) {
    mock.mock.mockImplementation(async () => new Response(bytes));
    await assert.rejects(filterFile(args, () => {}), { message: "retry" });
  }
});

test("log preview visibly escapes controls and preserves tabs and text", () => {
  assert.equal(logPreview("<tag>\t🧪\u0000\u001b\u007f\u0085\u061c\u200e\u2028\u202e\u2069"),
    "<tag>\t🧪⟦U+0000⟧⟦U+001B⟧⟦U+007F⟧⟦U+0085⟧⟦U+061C⟧⟦U+200E⟧⟦U+2028⟧⟦U+202E⟧⟦U+2069⟧");
});
