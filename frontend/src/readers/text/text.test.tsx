// @vitest-environment jsdom
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, beforeEach, expect, it, vi } from "vitest"
import { TextReader } from "./index"
import { sourceLink } from "./io"
import { textInfo, type TextInfo } from "./schema"

const base = "/_/files/item/2"
const text: TextInfo = {
  format: "txt",
  name: "sample.txt",
  sizeBytes: 70,
  lines: 19,
  pageUrl: base + "/page",
  originalUrl: base + "/original",
  levelsUrl: "",
  workerUrl: "/static/js/file-worker.js?v=123456781234",
}
const log: TextInfo = {
  ...text,
  format: "log",
  levelsUrl: base + "/levels",
  logCounts: [0, 0, 0, 17, 0, 2, 0],
}
function row(line: number, offset: number, text: string, level = 0) {
  return { line, offset, text, level, continued: false }
}
const first = row(1, 0, "éone")
const last = row(19, 65, "ONE!")
const workers: TestWorker[] = []
class TestWorker {
  onmessage: ((event: MessageEvent<unknown>) => void) | null = null
  postMessage = vi.fn()
  terminate = vi.fn()
  constructor(readonly url: string) {
    workers.push(this)
  }
  async send(payload: unknown) {
    await act(async () => this.onmessage?.(new MessageEvent("message", { data: payload })))
  }
}

const read = vi.fn<(url: string, options: RequestInit) => Promise<Response>>()
const button = (name: string) => screen.getByRole("button", { name })
const contents = () => screen.getByRole("region", { name: "File contents" })
beforeEach(() => {
  vi.stubGlobal("isSecureContext", true)
  vi.stubGlobal("Worker", TestWorker)
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }))
  vi.stubGlobal("fetch", read)
  read.mockImplementation(async () => Response.json({ rows: [first, last] }))
  history.replaceState(null, "", "/p/item")
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  read.mockReset()
  workers.length = 0
  window.getSelection()?.removeAllRanges()
})

it("binds the worker and all protected reads to the same original", () => {
  expect(textInfo.parse(log)).toEqual(log)
  for (const patch of [
    { workerUrl: "//elsewhere/file-worker.js" },
    { pageUrl: "/_/files/item/1/page" },
    { levelsUrl: "" },
  ]) {
    expect(textInfo.safeParse({ ...log, ...patch }).success).toBe(false)
  }
})

it("separates library origin from page cursors, retains the version, and drops revoked content", async () => {
  history.replaceState(null, "", "/p/item?from=q%3Dlogs&focus=1&file_version=2&line=19#file-line")
  read.mockResolvedValueOnce(Response.json({ rows: [last], previous: { offset: 0, end: 65 } }))
  const user = userEvent.setup()
  render(<TextReader file={text} focus />)
  await screen.findByText(last.text)
  expect(read).toHaveBeenCalledWith(
    text.pageUrl + "?line=19",
    expect.objectContaining({ cache: "no-store", mode: "same-origin", redirect: "error" }),
  )
  const previous = screen.getByRole("link", { name: "Previous page" })
  expect(previous.getAttribute("href")).toBe(
    "/p/item?from=q%3Dlogs&focus=1&file_version=2&offset=0&end=65#file-line",
  )
  read
    .mockResolvedValueOnce(new Response(null, { status: 503 }))
    .mockResolvedValueOnce(new Response(null, { status: 404 }))
  await user.click(previous)
  expect(inside().getByText(last.text)).toBeTruthy()
  expect(screen.getByRole("link", { name: "Download original" })).toBeTruthy()
  await user.click(previous)
  await screen.findByRole("alert")
  expect(screen.queryByText(last.text)).toBeNull()
  expect(screen.queryByRole("link")).toBeNull()
  expect(screen.queryByRole("button")).toBeNull()
})

function inside() {
  return within(contents())
}

it("highlights byte-offset matches, reuses the result window and restarts on case change", async () => {
  const user = userEvent.setup()
  render(<TextReader file={text} focus={false} />)
  await screen.findByText(first.text)
  await user.click(button("Find"))
  const input = await screen.findByRole("searchbox")
  await user.type(input, "one{Enter}")
  const worker = workers[0]
  expect(worker?.url).toBe(text.workerUrl)
  expect(worker?.postMessage).toHaveBeenCalledWith(
    expect.objectContaining({
      operation: "find",
      query: "one",
      caseSensitive: false,
      url: location.origin + text.originalUrl,
    }),
  )
  await worker?.send({
    result: {
      count: 2,
      matches: [
        { ordinal: 1, line: 1, lineOffset: 0, offset: 2, length: 3 },
        { ordinal: 2, line: 19, lineOffset: 65, offset: 65, length: 3 },
      ],
    },
  })
  expect(inside().getByRole("mark").textContent).toBe("one")
  expect(worker?.terminate).toHaveBeenCalledOnce()
  await user.click(button("Next match"))
  expect(inside().getByRole("mark").textContent).toBe("ONE")
  expect(workers).toHaveLength(1)
  await user.click(screen.getByLabelText("Match case"))
  expect(workers[1]?.postMessage).toHaveBeenCalledWith(
    expect.objectContaining({ caseSensitive: true }),
  )
  await workers[1]?.send({ failure: "stale" })
  expect(screen.getByRole("link", { name: "Reload artifact" }).getAttribute("href")).toBe("/p/item")
  expect(screen.queryByText(first.text)).toBeNull()
})

it("cancels a scan, aborts superseded pages and terminates workers on unmount", async () => {
  const user = userEvent.setup()
  const mounted = render(<TextReader file={text} focus={false} />)
  await screen.findByText(first.text)
  await user.click(button("Find"))
  await user.type(await screen.findByRole("searchbox"), "one{Enter}")
  await workers[0]?.send({ progress: 25 })
  expect(screen.getByRole("progressbar").getAttribute("value")).toBe("25")
  await user.click(button("Cancel"))
  expect(workers[0]?.terminate).toHaveBeenCalledOnce()
  expect(screen.queryByRole("progressbar")).toBeNull()
  await user.click(button("More file tools"))
  await user.click(screen.getByLabelText("Wrap lines"))
  expect(contents().closest("[data-no-wrap]")).toBeTruthy()
  await user.type(screen.getByLabelText("Go to line"), "19")
  read.mockImplementationOnce(() => new Promise(() => {}))
  await user.click(button("Go"))
  const [path, options] = read.mock.calls.at(-1) ?? []
  expect(path).toBe(text.pageUrl + "?line=19")
  await user.click(button("Find"))
  await user.type(await screen.findByRole("searchbox"), "{Enter}")
  expect(options?.signal?.aborted).toBe(true)
  mounted.unmount()
  expect(workers[1]?.terminate).toHaveBeenCalledOnce()
})

it("filters across the snapshot, escapes controls, expands selected context and returns to results", async () => {
  const user = userEvent.setup()
  const error = row(19, 65, "bad\u202e<img>", 5)
  read.mockImplementation(async (url) =>
    Response.json({ rows: url.includes("select=") ? [error] : [first, error] }),
  )
  render(<TextReader file={log} focus={false} />)
  await screen.findByText("bad⟦U+202E⟧<img>")
  expect(inside().queryByRole("img")).toBeNull()
  await user.click(button("Levels"))
  await user.click(screen.getByRole("checkbox", { name: /Unknown/ }))
  await user.click(button("Apply levels"))
  expect(workers[0]?.postMessage).toHaveBeenCalledWith(
    expect.objectContaining({
      operation: "filter",
      levels: 126,
      levelsURL: location.origin + log.levelsUrl,
    }),
  )
  await workers[0]?.send({ result: { count: 1, lines: [19] } })
  expect(inside().queryByText(first.text)).toBeNull()
  await user.click(button("Select line 19"))
  await user.click(button("More file tools"))
  await user.click(button("Show context"))
  expect(read.mock.lastCall?.[0]).toBe(log.pageUrl + "?line=14&from=14&through=19")
  expect(document.activeElement).toBe(button("Select line 19"))
  await user.click(button("Expand context"))
  expect(read.mock.lastCall?.[0]).toBe(log.pageUrl + "?line=9&from=9&through=19")
  await user.click(button("Return to results"))
  expect(read.mock.lastCall?.[0]).toBe(log.pageUrl + "?select=19")
  await user.click(button("More file tools"))
  await user.click(screen.getByRole("link", { name: "Jump to end" }))
  expect(read.mock.lastCall?.[0]).toBe(log.pageUrl + "?tail=1")
})

it("copies original bytes between UTF-8 text endpoints and refuses oversize copies", async () => {
  const user = userEvent.setup()
  read.mockResolvedValueOnce(Response.json({ rows: [first, row(2, 7, last.text)] }))
  render(<TextReader file={{ ...text, sizeBytes: 2 ** 21 }} focus={false} />)
  const a = (await screen.findByText(first.text)).firstChild
  const b = screen.getByText(last.text).firstChild
  if (!a || !b) throw new Error("Missing source")
  window.getSelection()?.setBaseAndExtent(a, 1, b, 3)
  await user.click(button("More file tools"))
  await user.click(button("Copy selection"))
  expect(workers[0]?.postMessage).toHaveBeenCalledWith(
    expect.objectContaining({ operation: "copy", start: 2, end: 10 }),
  )
  await workers[0]?.send({ result: new Uint8Array(new TextEncoder().encode("one\r\nONE")) })
  await waitFor(async () => expect(await navigator.clipboard.readText()).toBe("one\r\nONE"))
  await user.click(button("More file tools"))
  await user.click(button("Copy all"))
  expect(workers).toHaveLength(1)
  expect(screen.getByRole("link", { name: "Download original" }).getAttribute("href")).toBe(
    text.originalUrl,
  )
})

it("resolves log copy bounds on the server and drops the page if access expires during copy", async () => {
  const user = userEvent.setup()
  await navigator.clipboard.writeText("previous")
  render(<TextReader file={log} focus={false} />)
  await screen.findByText(first.text)
  await user.click(button("More file tools"))
  await user.type(screen.getByLabelText("Copy lines"), "2")
  await user.type(screen.getByLabelText("to"), "5")
  read.mockResolvedValueOnce(Response.json({ start: 7, end: 18 }))
  await user.click(button("Copy"))
  expect(read.mock.lastCall?.[0]).toBe(log.pageUrl + "?bounds=2,5")
  expect(workers[0]?.postMessage).toHaveBeenCalledWith(
    expect.objectContaining({ operation: "copy", start: 7, end: 18 }),
  )
  await workers[0]?.send({ failure: "unavailable" })
  expect(screen.queryByText(first.text)).toBeNull()
  expect(screen.queryByRole("link")).toBeNull()
  expect(await navigator.clipboard.readText()).toBe("previous")
})

it("preserves a pinned page on the desktop custom scheme", () => {
  const current = new URL("mygo://localhost/p/sample--item?from=type%3Dtxt")
  expect(sourceLink(current, true, { line: 8 }, "2")).toBe(
    "/p/sample--item?from=type%3Dtxt&focus=1&file_version=2&line=8#file-line",
  )
})
