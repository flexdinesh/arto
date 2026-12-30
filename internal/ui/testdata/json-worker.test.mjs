import assert from "node:assert/strict";
import { test } from "node:test";
import { children, expand, find, pointer, value, view } from "../static/js/json-worker.js";

const url = "https://arto.test/_/files/artifact/2/original";
const chunkBytes = 256 * 1024;
const copyBytes = 1024 * 1024;
const noop = () => {};

function fixture(t, input, status = 206) {
  const bytes = Buffer.from(input);
  const reads = [];
  t.mock.method(globalThis, "fetch", async (requestedURL, options) => {
    assert.equal(requestedURL, url);
    assert.equal(options.cache, "no-store");
    assert.equal(options.credentials, "same-origin");
    assert.equal(options.redirect, "error");
    if (status !== 206) return new Response(null, { status });
    const [, lower, upper] = /^bytes=(\d+)-(\d+)$/.exec(options.headers.Range);
    const start = Number(lower);
    const end = Number(upper) + 1;
    assert(start < end && end <= bytes.length && end - start <= chunkBytes);
    reads.push([start, end]);
    return new Response(bytes.subarray(start, end), {
      status: 206,
      headers: { "Content-Range": "bytes " + start + "-" + (end - 1) + "/" + bytes.length },
    });
  });
  return { job: { url, size: bytes.length }, bytes, reads };
}

test("formats only structural whitespace and copies original tokens verbatim", async (t) => {
  const source = '\ufeff \r\n{ "__proto__" : [ 9007199254740993, -0, 1E+07, false, null, "\\u0061", "\\\"", {}, [] ] } \r\n';
  const { job } = fixture(t, source);
  const compact = await view({ ...job, mode: "minified" }, noop);
  assert.deepEqual(compact, { text: '{"__proto__":[9007199254740993,-0,1E+07,false,null,"\\u0061","\\\"",{},[]]}' });
  const formatted = await view({ ...job, mode: "formatted", all: true }, noop);
  assert.equal(formatted.text, [
    "{", '  "__proto__": [', "    9007199254740993,", "    -0,", "    1E+07,",
    "    false,", "    null,", '    "\\u0061",', '    "\\\"",', "    {},", "    []", "  ]", "}",
  ].join("\n"));
  assert.deepEqual(await value({ ...job, start: 0, end: job.size }, noop), { text: source });
  assert.deepEqual(await value({ ...job, start: 0 }, noop), { text: source.slice(source.indexOf("{"), source.lastIndexOf("}") + 1) });
});

test("children and expansion use order, counts, and exact resume offsets", async (t) => {
  const source = '[{"x":[null,false],"y":[]},' + Array.from({ length: 249 }, (_, i) => String(i)).join(",") + "]";
  const { job } = fixture(t, source);
  const root = { ...job, parentStart: 0, parentKind: "array" };
  const first = await children(root, noop);
  assert.equal(first.rows.length, 200);
  assert.equal(first.rows[0].kind, "object");
  assert.equal(first.rows[0].count, 2);
  assert.equal(first.rows[1].preview, "0");
  assert.deepEqual(first.groups, []);
  assert.equal(first.next.index, 200);
  const last = await children({ ...root, cursor: first.next }, noop);
  assert.equal(last.rows.length, 50);
  assert.equal(last.rows.at(-1).preview, "248");
  assert.equal(last.next, undefined);

  const batch = await expand(root, noop);
  assert.equal(batch.rows.length, 200);
  const object = batch.groups.find((group) => group.parentStart === batch.rows[0].start);
  assert.deepEqual(object.rows.map((node) => node.key), ['"x"', '"y"']);
  const array = batch.groups.find((group) => group.parentStart === object.rows[0].start);
  assert.deepEqual(array.rows.map((node) => node.preview), ["null", "false"]);
  assert.equal(array.next, undefined);
});

test("the nested limit folds later containers without hiding their siblings", async (t) => {
  const source = '{"a":[1,2,3],"b":{"c":[4]},"last":-0}';
  const { job } = fixture(t, source);
  const batch = await expand({ ...job, parentStart: 0, parentKind: "object", limit: 2 }, noop);
  assert.deepEqual(batch.rows.map((node) => node.key), ['"a"', '"b"', '"last"']);
  assert.equal(batch.rows[1].count, 1);
  assert.equal(batch.next, undefined);
  assert.equal(batch.groups.length, 1);
  assert.deepEqual(batch.groups[0].rows.map((node) => node.preview), ["1", "2"]);
  assert.deepEqual(batch.groups[0].next, { offset: source.indexOf("3"), index: 2 });
});

test("find matches decoded tokens and reports full paths past large payloads and range seams", async (t) => {
  const source = '{"large":"' + "a".repeat(25 * 1024 * 1024 - 200) +
    '","a\\u002fb~c":[{"escaped\\u005fkey":"\\ud83e\\uddea\\u0021"}]}';
  const { job, reads, bytes } = fixture(t, source);
  const result = await find({ ...job, query: "escaped_key" }, noop);
  assert.equal(reads.length, 100);
  assert.equal(reads.at(-1)[1], bytes.length);
  assert.equal(result.count, 1);
  assert.equal(result.match.offset, bytes.indexOf("escaped"));
  assert.equal(result.match.part, "key");
  assert.deepEqual(result.match.path.map((node) => node.kind), ["object", "array", "object", "string"]);
  assert.equal(result.match.path.at(-1).key, '"escaped\\u005fkey"');
  assert.equal(result.match.path.at(-1).preview, '"\\ud83e\\uddea\\u0021"');
  assert.equal((await pointer({ ...job, path: result.match.path }, noop)).text, "/a~1b~0c/0/escaped_key");
  assert.equal((await find({ ...job, query: "🧪!" }, noop)).match.offset, bytes.indexOf("\\ud83e"));

  const across = '"' + "a".repeat(chunkBytes - 4) + "\\ud83e\\uddea!";
  const { job: split } = fixture(t, across + '"');
  const seam = await find({ ...split, query: "a🧪!" }, noop);
  assert.equal(seam.count, 1);
  assert.equal(seam.match.offset, chunkBytes - 4);
});

test("view pages continue within long UTF-8 tokens and bounded formatting is resumable", async (t) => {
  const source = '["' + '🧪'.repeat(chunkBytes / 2) + '",' + "false,".repeat(240) + "-0]";
  const { job } = fixture(t, source);
  let cursor;
  let combined = "";
  let inside = false;
  do {
    const page = await view({ ...job, mode: "formatted", cursor }, noop);
    assert(Buffer.byteLength(page.text) <= 32 * 1024);
    assert(page.text.split("\n").length <= 200);
    assert(!page.text.includes("\ufffd"));
    combined += page.text;
    cursor = page.next;
    inside ||= page.withinToken;
  } while (cursor);
  assert(inside);
  assert.equal(combined, '[\n  "' + '🧪'.repeat(chunkBytes / 2) + '",\n  ' + "false,\n  ".repeat(240) + "-0\n]");

  const giant = '"' + "a".repeat(copyBytes) + '"';
  const { job: large } = fixture(t, giant);
  await assert.rejects(view({ ...large, mode: "formatted", all: true }, noop), { message: "copy-limit" });
  await assert.rejects(value({ ...large, start: 0, end: large.size }, noop), { message: "copy-limit" });
});

test("find keeps a bounded result window even with overlapping matches", async (t) => {
  const text = '"' + "a".repeat(4000) + '"';
  const { job } = fixture(t, text);
  const result = await find({ ...job, query: "aa", ordinal: 200 }, noop);
  assert.equal(result.count, 3999);
  assert.equal(result.matches.length, 17);
  assert.equal(result.match.offset, 200);
});

test("deep tree paths preserve selected values, original order, and array pointers", async (t) => {
  const source = "[".repeat(255) + '{"":"needle"}' + "]".repeat(255);
  const { job } = fixture(t, source);
  const result = await find({ ...job, query: "needle" }, noop);
  assert.equal(result.count, 1);
  assert.equal(result.match.path.length, 257);
  const { start, end } = result.match.path.at(-1);
  assert.equal((await value({ ...job, start, end }, noop)).text, '"needle"');
  assert.equal((await pointer({ ...job, path: result.match.path }, noop)).text, "/0".repeat(255) + "/");
  assert.equal((await pointer({ ...job, path: result.match.path.slice(0, 1) }, noop)).text, "");
});

test("pointer and exact source copy limit count UTF-8 output bytes", async (t) => {
  const exact = '"' + "a".repeat(copyBytes - 2) + '"';
  const { job } = fixture(t, exact);
  assert.equal((await value({ ...job, start: 0, end: job.size }, noop)).text, exact);

  const rawKey = String.raw`\u0061`.repeat(copyBytes / 4);
  const { job: escaped } = fixture(t, '{"' + rawKey + '":false}');
  const path = [{ start: 0 }, { keyStart: 1, keyEnd: rawKey.length + 3 }];
  assert.equal((await pointer({ ...escaped, path }, noop)).text, "/" + "a".repeat(copyBytes / 4));
});

test("stale and unavailable versions halt worker reads and preserve their status", async (t) => {
  for (const status of [401, 403, 404, 409, 503]) {
    const { job } = fixture(t, "false", status);
    await assert.rejects(view({ ...job, mode: "minified" }, noop), { status });
    await assert.rejects(pointer({ ...job, path: [{ start: 0 }] }, noop), { status });
  }
});
