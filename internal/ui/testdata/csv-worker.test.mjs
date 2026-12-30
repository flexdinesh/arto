import assert from "node:assert/strict";
import { once } from "node:events";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { Worker } from "node:worker_threads";
import { CSVParser, formulaRisk } from "../static/js/csv-parser.js";
import { CSVWorker } from "../static/js/csv-worker.js";

const sourceURL = "https://arto.test/_/files/artifact/2/original";
const chunkBytes = 256 * 1024;
const copyBytes = 1024 * 1024;
const maxBytes = 25 * copyBytes;
const encoder = new TextEncoder();
const decoder = new TextDecoder("utf-8", { ignoreBOM: true });

function parse(source, rangeSize) {
  const bytes = encoder.encode(source);
  const parser = new CSVParser(bytes.length);
  for (let start = 0; start < bytes.length; start += rangeSize) {
    parser.push(bytes.subarray(start, start + rangeSize));
  }
  parser.finish();
  const rows = [];
  let formulas = 0;
  let start = 0;
  for (let row = 0; row < parser.records.count; row++) {
    const end = parser.records.select(row);
    const cells = [];
    while (start <= end) {
      const next = parser.keys.indexOf(0, start);
      cells.push(decoder.decode(parser.keys.subarray(start, next)));
      if (formulaRisk(parser.keys, start, next)) formulas++;
      start = next + 1;
    }
    rows.push(cells);
  }
  return { rows, formulas };
}

test("CSV parser matches shared fixtures across every small range size", async (t) => {
  const fixtures = JSON.parse(readFileSync(new URL("./csv-fixtures.json", import.meta.url), "utf8"));
  for (const { name, source, records, error, formula } of fixtures) {
    await t.test(name, () => {
      for (const rangeSize of [1, 2, 3, 5, 8, 256 * 1024]) {
        if (error) {
          assert.throws(() => parse(source, rangeSize), {
            code: error.code, line: error.line, record: error.record, field: error.field,
          });
        } else {
          const actual = parse(source, rangeSize);
          assert.deepEqual(actual.rows, records);
          if (formula != null) assert.equal(actual.formulas, formula);
        }
      }
    });
  }
});

function mockOriginal(t, content) {
  const bytes = typeof content === "string" ? encoder.encode(content) : content;
  const ranges = [];
  const heads = [];
  const fixture = { bytes, ranges, heads, status: 0 };
  t.mock.method(globalThis, "fetch", async (url, options) => {
    assert.equal(url, sourceURL);
    assert.equal(options.cache, "no-store");
    assert.equal(options.mode, "same-origin");
    assert.equal(options.credentials, "same-origin");
    assert.equal(options.redirect, "error");
    if (options.method === "HEAD") {
      heads.push(url);
      assert.equal(options.headers, undefined);
      return new Response(null, { status: fixture.status || 200 });
    }
    const [, first, last] = /^bytes=(\d+)-(\d+)$/.exec(options.headers.Range);
    const start = Number(first);
    const end = Number(last) + 1;
    assert(end > start && end <= bytes.length && end - start <= chunkBytes);
    ranges.push([start, end]);
    if (fixture.status) return new Response(null, { status: fixture.status });
    return new Response(bytes.subarray(start, end), {
      status: 206,
      headers: { "Content-Range": `bytes ${start}-${end - 1}/${bytes.length}` },
    });
  });
  return fixture;
}

function init(worker, fixture, progress) {
  return worker.request({ type: "init", url: sourceURL, size: fixture.bytes.length }, progress);
}

test("pages preserve original records, duplicate headers, empty and missing cells", async (t) => {
  const fixture = mockOriginal(t, "\uFEFFname,name,\n001,,x,extra\r\n\n002,last");
  const worker = new CSVWorker();
  assert.deepEqual(await init(worker, fixture), { records: 4, columns: 4 });
  const page = await worker.request({ type: "page" });
  assert.equal(page.matched, 3);
  assert.equal(page.total, 3);
  assert.deepEqual(page.headers, [
    { text: "name", more: false }, { text: "name", more: false }, { text: "", more: false }, null,
  ]);
  assert.deepEqual(page.rows.map(({ record, cells }) => [record, cells.map((cell) => cell?.text ?? null)]), [
    [2, ["001", "", "x", "extra"]],
    [3, ["", null, null, null]],
    [4, ["002", "last", null, null]],
  ]);
  const headerless = await worker.request({ type: "view", hasHeader: false });
  assert.equal(headerless.headers, null);
  assert.equal(headerless.total, 4);
  assert.deepEqual(headerless.rows.map(({ record }) => record), [1, 2, 3, 4]);
  assert.deepEqual(await worker.request({ type: "inspect", record: 1, column: 1 }), {
    text: "name", more: false, nextOffset: null,
  });
  assert.equal(await worker.request({ type: "inspect", record: 1, column: 3 }), null);
  assert.deepEqual(fixture.ranges, [[0, fixture.bytes.length]]);
  assert.equal(fixture.heads.length, 4);
});

test("header-only and one-column sheets can switch header mode", async (t) => {
  const worker = new CSVWorker();
  await init(worker, mockOriginal(t, "0001"));
  const header = await worker.request({ type: "page" });
  assert.deepEqual(header.rows, []);
  assert.equal(header.headers[0].text, "0001");
  const data = await worker.request({ type: "view", hasHeader: false });
  assert.equal(data.rows[0].record, 1);
  assert.equal(data.rows[0].cells[0].text, "0001");
});

test("whole-table find is literal, respects cell boundaries, and combines column filters with AND", async (t) => {
  const prefix = "name,tag,notes\r\n" + "alpha,yes,quiet\r\n".repeat(110000);
  const suffix =
    'Late K[+]🧪,yes,quiet\r\nskip K[+]🧪,no,quiet\r\nname,yes,"K[+]🧪\r\ncontinued"\r\nname,yes,K[+]🧪';
  const fixture = mockOriginal(t, prefix + suffix);
  const worker = new CSVWorker();
  const loaded = [];
  await init(worker, fixture, (phase, value, total) => loaded.push([phase, value, total]));
  assert.deepEqual(fixture.ranges[0], [0, chunkBytes]);
  assert.deepEqual(loaded.at(-1), ["load", fixture.bytes.length, fixture.bytes.length]);
  assert.equal(fixture.ranges.length, Math.ceil(fixture.bytes.length / chunkBytes));
  const page = await worker.request({
    type: "view", find: "K[+]🧪", filters: [{ column: 1, query: "yes" }, { column: 2, query: "continued" }],
  });
  assert.equal(page.total, 110004);
  assert.equal(page.matched, 1);
  assert.equal(page.rows[0].record, 110004);
  assert.equal(page.rows[0].cells[2].text, "K[+]🧪\r\ncontinued");
  for (const find of ["a,yes", "YES", "notes"]) {
    assert.equal((await worker.request({ type: "view", find })).matched, 0);
  }
  assert.equal(fixture.ranges.length, loaded.length);
});

test("exact decimal sort is stable and keeps missing, empty and invalid values last in both directions", async (t) => {
  const records = [
    "name,value", "one,001", "one-decimal,1.000", "zero,-0", "big,9007199254740993",
    "big-smaller,9007199254740992", "empty,", "invalid,1e2", "negative,-.0002",
    "small,+.00010", "large-negative,-100.01", "also-negative,-100.0100",
    "smaller,0.00009", "missing", "also-zero,0.", "space, 7", "invalid-dot,.",
    "tiny,0." + "0".repeat(400) + "1", "long-positive,1" + "0".repeat(400),
  ];
  const worker = new CSVWorker();
  await init(worker, mockOriginal(t, records.join("\n")));
  const numeric = async (direction) => (await worker.request({
    type: "view", sort: { column: 1, mode: "numeric", direction },
  })).rows.map(({ record }) => record);
  assert.deepEqual(await numeric("asc"), [11, 12, 9, 4, 15, 18, 13, 10, 2, 3, 6, 5, 19, 7, 8, 14, 16, 17]);
  assert.deepEqual(await numeric("desc"), [19, 5, 6, 2, 3, 10, 13, 18, 4, 15, 9, 11, 12, 7, 8, 14, 16, 17]);
  const filtered = await worker.request({
    type: "view", find: "neg", sort: { column: 1, mode: "numeric", direction: "desc" },
  });
  assert.deepEqual(filtered.rows.map(({ record }) => record), [9, 11, 12]);
});

test("text sort is deterministic with exact Unicode spelling and stable ties", async (t) => {
  const worker = new CSVWorker();
  await init(worker, mockOriginal(t, "h,x\na,🧪\nb,é\nc,Z\nd,\ne\nf,Z\ng, A\nh,K\ni,\uE000\nj,A"));
  const order = async (direction) => (await worker.request({
    type: "view", sort: { column: 1, mode: "text", direction },
  })).rows.map(({ record }) => record);
  assert.deepEqual(await order("asc"), [8, 11, 4, 7, 3, 9, 10, 2, 5, 6]);
  assert.deepEqual(await order("desc"), [2, 10, 9, 3, 4, 7, 11, 8, 5, 6]);
});

test("late column paging and selection cross viewport boundaries in the sorted view", async (t) => {
  const columns = 500001;
  const header = ",".repeat(columns - 1) + "last";
  const makeRow = (row) => Array.from({ length: 14 }, (_, col) => `${row}:${col}`).join(",");
  const rows = Array.from({ length: 42 }, (_, row) => makeRow(row));
  rows.push(",".repeat(columns - 1) + "late ✨");
  const fixture = mockOriginal(t, [header, ...rows].join("\n"));
  const worker = new CSVWorker();
  await init(worker, fixture);
  const first = await worker.request({ type: "page" });
  assert.equal(first.rows.length, 32);
  assert.equal(first.rows[0].cells.length, 12);
  const record = await worker.request({ type: "view", find: "late ✨", columnStart: columns - 1 });
  assert.equal(record.headers[0].text, "last");
  assert.equal(record.rows[0].cells[0].text, "late ✨");
  assert.equal(record.rows[0].record, 44);
  await worker.request({ type: "view", sort: { column: 0, mode: "text", direction: "desc" } });
  const before = await worker.request({ type: "page", rowStart: 31, columnStart: 11 });
  const after = await worker.request({ type: "page", rowStart: 32, columnStart: 12 });
  const selection = await worker.request({
    type: "copy", rowStart: 31, rowEnd: 32, columnStart: 11, columnEnd: 12,
  });
  assert.equal(selection.text, before.rows.slice(0, 2).map(({ cells }) =>
    cells.slice(0, 2).map(({ text }) => text).join("\t")).join("\n"));
  assert.equal(selection.text.split("\n")[1].split("\t")[1], after.rows[0].cells[0].text);
  assert.equal(selection.risk, false);
});

test("continued inspection preserves UTF-8, escaped quotes and CRLF across range seams", async (t) => {
  const prefix = "head\r\n\"";
  const beforeEmoji = "x".repeat(chunkBytes - prefix.length - 1);
  const fill = "y".repeat(chunkBytes - Buffer.byteLength(prefix + beforeEmoji + "🧪") % chunkBytes - 1);
  const tail = "z".repeat(chunkBytes - 4);
  const raw = beforeEmoji + "🧪" + fill + '""\r\n' + tail + "\r\nfinal";
  const value = beforeEmoji + "🧪" + fill + '"\r\n' + tail + "\r\nfinal";
  const fixture = mockOriginal(t, prefix + raw + '"');
  const worker = new CSVWorker();
  await init(worker, fixture);
  const find = await worker.request({ type: "view", find: '"\r\nz' });
  assert.equal(find.matched, 1);
  assert.deepEqual(find.rows[0].cells[0], { text: "x".repeat(128), more: true });
  let offset = 0;
  let actual = "";
  do {
    const part = await worker.request({ type: "inspect", record: 2, column: 0, offset });
    assert(Buffer.byteLength(part.text) <= 32 * 1024);
    actual += part.text;
    offset = part.nextOffset;
    assert.equal(part.more, offset !== null);
  } while (offset !== null);
  assert.equal(actual, value);
  assert.equal(fixture.ranges.length, Math.ceil(fixture.bytes.length / chunkBytes));
});

test("rectangular TSV quotes tabs, newlines and quotes without changing formula-like values", async (t) => {
  const source = 'a,b,c,d,e,f\r\n"quoted\tcell","a""b","x\r\ny", 　＝CMD,plain,\r\n" \ttext",＋2,  @user, -12\n';
  const worker = new CSVWorker();
  await init(worker, mockOriginal(t, source));
  assert.deepEqual(await worker.request({
    type: "copy", rowStart: 0, rowEnd: 1, columnStart: 0, columnEnd: 5,
  }), {
    text: '"quoted\tcell"\t"a""b"\t"x\r\ny"\t 　＝CMD\tplain\t\n" \ttext"\t＋2\t  @user\t -12\t\t',
    risk: true,
  });
  const safe = await worker.request({ type: "copy", rowStart: 0, rowEnd: 0, columnStart: 4, columnEnd: 5 });
  assert.deepEqual(safe, { text: "plain\t", risk: false });
});

test("copy caps encoded UTF-8 including TSV separators and escaping", async (t) => {
  const exact = "é".repeat(copyBytes / 2);
  const tooLongAfterQuoting = '"\t' + "a".repeat(copyBytes - 2) + '"';
  const worker = new CSVWorker();
  await init(worker, mockOriginal(t, `key\n${exact}\n${tooLongAfterQuoting}\n${exact},\n`));
  const copy = (row, columnEnd = 0) => worker.request({
    type: "copy", rowStart: row, rowEnd: row, columnStart: 0, columnEnd,
  });
  assert.equal(Buffer.byteLength((await copy(0)).text), copyBytes);
  await assert.rejects(copy(1), { message: "copy-limit" });
  await assert.rejects(copy(2, 1), { message: "copy-limit" });
});

test("25 MiB tall sheet retains late matches and can page to the last original record", async (t) => {
  const bytes = new Uint8Array(maxBytes).fill(10);
  bytes.set(encoder.encode("last"), bytes.length - 4);
  const fixture = mockOriginal(t, bytes);
  const worker = new CSVWorker();
  assert.deepEqual(await init(worker, fixture), { records: maxBytes - 3, columns: 1 });
  const last = await worker.request({ type: "page", rowStart: maxBytes - 5 });
  assert.deepEqual(last.rows, [{ record: maxBytes - 3, cells: [{ text: "last", more: false }] }]);
  const match = await worker.request({ type: "view", find: "last" });
  assert.equal(match.matched, 1);
  assert.equal(match.rows[0].record, maxBytes - 3);
  assert.equal(fixture.ranges.length, maxBytes / chunkBytes);
});

test("range failures are bounded and cached views reject stale or lost access", async (t) => {
  const fixture = mockOriginal(t, "header\nvalue");
  const worker = new CSVWorker();
  fixture.status = 409;
  await assert.rejects(init(worker, fixture), { message: "stale", status: 409 });
  fixture.status = 0;
  await init(worker, fixture);
  fixture.status = 404;
  await assert.rejects(worker.request({ type: "page" }), { message: "unavailable", status: 404 });
  fixture.status = 0;
  await assert.rejects(worker.request({ type: "inspect", record: 2, column: 0 }), { message: "retry" });
  await init(worker, fixture);
  fixture.status = 409;
  await assert.rejects(worker.request({ type: "page" }), { message: "stale", status: 409 });
  assert.equal(fixture.ranges.length, 3);
});

test("reject mismatched range metadata or length", async (t) => {
  const mock = t.mock.method(globalThis, "fetch", async () => new Response("ab", {
    status: 206,
    headers: { "Content-Range": "bytes 1-2/2" },
  }));
  const worker = new CSVWorker();
  const request = { type: "init", url: sourceURL, size: 2 };
  await assert.rejects(worker.request(request), { message: "retry" });
  mock.mock.mockImplementation(async () => new Response("a", {
    status: 206,
    headers: { "Content-Range": "bytes 0-1/2" },
  }));
  await assert.rejects(worker.request(request), { message: "retry" });
});

test("dedicated worker reports correlated progress and terminates during a pending read", async (t) => {
  const worker = new Worker(`
    const { parentPort, workerData } = require("node:worker_threads");
    globalThis.self = { postMessage: (message) => parentPort.postMessage(message) };
    const size = 256 * 1024;
    globalThis.fetch = async (url, { headers }) => {
      if (headers.Range !== "bytes=0-" + (size - 1)) return new Promise(() => {});
      return new Response(new Uint8Array(size).fill(97), {
        status: 206,
        headers: { "Content-Range": "bytes 0-" + (size - 1) + "/" + (size + 1) },
      });
    };
    import(workerData).then(() => parentPort.on("message", (data) => self.onmessage({ data })));
  `, { eval: true, workerData: new URL("../static/js/csv-worker.js", import.meta.url).href });
  t.after(() => worker.terminate());
  worker.postMessage({ id: 17, type: "init", url: sourceURL, size: chunkBytes + 1 });
  const [message] = await once(worker, "message");
  assert.deepEqual(message, { id: 17, type: "progress", phase: "load", loaded: chunkBytes, total: chunkBytes + 1 });
  assert.equal(await worker.terminate(), 1);
});
