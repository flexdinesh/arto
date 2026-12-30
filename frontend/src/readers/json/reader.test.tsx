// @vitest-environment jsdom
import { FileAccess } from "../access"
import { afterEach, beforeEach, expect, it, vi } from "vitest"
import { cleanup, render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import {
  children,
  expand,
  find,
  pointer,
  value,
  view,
} from "../../../../internal/ui/static/js/json-worker.js"
import { JSONReader } from "./index"
import { JSONSource } from "./source"
import { jsonInfo, type JSONInfo } from "./schema"

// Exercise the shipped worker's range, search, paging and copy code in process.
const operations = { children, expand, find, pointer, value, view }
const terminate = vi.fn()
class WorkerPort {
  onmessage?: (event: MessageEvent<unknown>) => void
  terminate = terminate
  async postMessage(job: { type: keyof typeof operations }) {
    const send = (data: unknown) => this.onmessage?.(new MessageEvent("message", { data }))
    try {
      const result = await operations[job.type](job, (offset: number) =>
        send({ type: "progress", offset }),
      )
      send({ type: "result", ...result })
    } catch (error) {
      const status = error instanceof Error && "status" in error ? error.status : 0
      send({ type: "error", status, reason: error instanceof Error ? error.message : "retry" })
    }
  }
}

beforeEach(() => {
  vi.stubGlobal("isSecureContext", true)
  terminate.mockClear()
  vi.stubGlobal("Worker", WorkerPort)
  vi.stubGlobal("ClipboardItem", undefined)
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }))
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

function start(source: string, depth = 2) {
  const user = userEvent.setup()
  const write = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue(undefined)
  const bytes = new TextEncoder().encode(source)
  const file = jsonInfo.parse({
    format: "json",
    name: "test.json",
    lines: 1,
    sizeBytes: bytes.length,
    depth,
    workerUrl: "/static/js/json-worker.js?v=0123456789ab",
    originalUrl: "/_/files/one/2/original",
    pageUrl: "/_/files/one/2/page",
    initial: {
      root: { kind: "array", index: 0, entry: 0, start: 0, end: bytes.length, count: 1 },
      rows: [{ kind: "object", start: 1, entry: 1, end: bytes.length - 1, index: 0, count: 1 }],
    },
  })
  const fetch = vi.fn(async (_url: string, options: RequestInit) => {
    const range = new Headers(options.headers).get("Range")
    const [start, end] = range?.slice(6).split("-").map(Number) ?? []
    if (start === undefined || end === undefined) throw new Error("Missing range")
    return new Response(bytes.slice(start, end + 1), {
      status: 206,
      headers: { "Content-Range": "bytes " + start + "-" + end + "/" + bytes.length },
    })
  })
  vi.stubGlobal("fetch", fetch)
  const openSource = vi.fn()
  const click = async (name: string | RegExp) =>
    user.click(await screen.findByRole("button", { name }))
  return { user, file, fetch, click, write, openSource }
}

const lines = () =>
  [...screen.getByRole("tree").querySelectorAll(".json-line")].map((line) => line.textContent)

it("opens as the file's own JSON, folds a container to its count and copies exact values", async () => {
  const { user, file, click, write, openSource } = start(
    '[{"b":[1.200e+30,"0420"],"2":{},"a~/1":null}]',
  )
  render(<JSONReader file={file} focus={false} openSource={openSource} />)
  await screen.findByText("1.200e+30")
  expect(lines()).toEqual([
    "[",
    "{",
    '"b": [',
    "1.200e+30,",
    '"0420"',
    "],",
    '"2": {},',
    '"a~/1": null',
    "}",
    "]",
  ])
  await user.click(screen.getByRole("treeitem", { name: /"b"/ }))
  expect(screen.getByRole("treeitem", { name: /"b"/ }).textContent).toBe('"b": […],2 items')
  expect(screen.queryByText("1.200e+30")).toBeNull()
  await click("Expand all")
  await user.click(screen.getByText("1.200e+30"))
  await click("More file tools")
  await click("Copy value")
  await waitFor(() => expect(write).toHaveBeenCalledWith("1.200e+30"))
  await user.click(screen.getByText('"a~/1"'))
  await click("Copy path")
  await waitFor(() => expect(write).toHaveBeenCalledWith("/0/a~0~11"))
  await click("Collapse all")
  expect(lines()).toEqual(["[", "{…}3 keys", "]"])
})

it("moves by keyboard and adds further children below the ones shown", async () => {
  const { user, file, openSource } = start("[[" + "7,".repeat(204) + "-0]]")
  const child = file.initial.rows[0]
  if (!child) throw new Error("Missing fixture")
  child.kind = "array"
  child.count = 205
  render(<JSONReader file={file} focus={false} openSource={openSource} />)
  const more = await screen.findByRole("treeitem", { name: "Show more, 5 items left" })
  screen.getByRole("treeitem", { selected: true }).focus()
  await user.keyboard("{End}")
  expect(document.activeElement).toBe(more)
  await user.keyboard("{Enter}")
  await waitFor(() => expect(document.activeElement?.getAttribute("aria-posinset")).toBe("201"))
  expect(screen.getAllByRole("treeitem")).toHaveLength(207)
  await user.keyboard("{End}")
  expect(document.activeElement?.textContent).toBe("-0")
  await user.keyboard("{ArrowLeft}{ArrowLeft}")
  expect(document.activeElement?.textContent).toBe("[…]205 items")
  expect(screen.getAllByRole("treeitem")).toHaveLength(2)
})

it("reads nothing from a large file until a branch is opened", async () => {
  const { user, file, fetch, openSource } = start('[{"a":[true]}]' + " ".repeat(1 << 20))
  file.initial.rows = [{ kind: "object", start: 1, entry: 1, end: 13, index: 0, count: 1 }]
  render(<JSONReader file={file} focus={false} openSource={openSource} />)
  expect(lines()).toEqual(["[", "{…}1 key", "]"])
  expect(fetch).not.toHaveBeenCalled()
  await user.click(screen.getByText("{…}"))
  await screen.findByText('"a"')
  expect(lines()).toEqual(["[", "{", '"a": […]1 item', "}", "]"])
})

it("reveals a match in a folded branch and opens cached matches at UTF-8 byte offsets", async () => {
  const source = '[{"a":' + "[".repeat(220) + '"éxyxy"' + "]".repeat(220) + "}]"
  const { user, file, click, openSource, fetch } = start(source, 222)
  render(<JSONReader file={file} focus openSource={openSource} />)
  await screen.findByText('"éxyxy"')
  await click("Collapse all")
  await click("Find")
  await user.type(await screen.findByRole("searchbox"), "xy{Enter}")
  const match = await screen.findByRole("treeitem", { name: /éxyxy/ })
  expect(match).toBe(document.activeElement)
  if (!screen.queryByRole("searchbox")) await click("Find")
  const reads = fetch.mock.calls.length
  await click("Next match")
  expect(fetch).toHaveBeenCalledTimes(reads)
  await click("More file tools")
  await click("Open in Original")
  expect(openSource).toHaveBeenCalledWith(
    new TextEncoder().encode(source.slice(0, source.lastIndexOf("xy"))).length,
  )
})

function Source({ file }: { file: JSONInfo }) {
  return (
    <JSONSource file={file} original={<p>Original lines</p>}>
      {({ actions, body }) => (
        <>
          {actions}
          {body}
        </>
      )}
    </JSONSource>
  )
}

it("pages inside a token and copies the full chosen representation", async () => {
  const text = "x".repeat(32768)
  const { file, click, write } = start('[ { "x": "' + text + 'end" } ]')
  render(<Source file={file} />)
  await click(/JSON text.*Original/)
  await click("Formatted")
  const output = await screen.findByLabelText("JSON representation")
  await waitFor(() => expect(document.activeElement).toBe(output))
  expect(output.textContent).toMatch(/^\[\n {2}\{\n {4}"x": "/)
  expect(output.textContent).not.toContain("end")
  await click("Next page")
  await waitFor(() => expect(output.textContent).toContain("end"))
  await click("Previous page")
  await waitFor(() => expect(output.textContent).not.toContain("end"))
  await click(/JSON text.*Formatted/)
  await click("Minified")
  await click("Copy")
  await waitFor(() => expect(write).toHaveBeenCalledWith('[{"x":"' + text + 'end"}]'))
  await click(/JSON text.*Minified/)
  await click("Original")
  expect(await screen.findByText("Original lines")).toBeTruthy()
})

it.each([403, 409])("clears the tree and source together after %i", async (status) => {
  const { file, click, fetch, openSource } = start('[{"a":true}]')
  render(
    <FileAccess>
      <JSONReader file={file} openSource={openSource} focus={false} />
      <Source file={file} />
    </FileAccess>,
  )
  await screen.findByRole("treeitem", { name: /true/ })
  fetch.mockResolvedValueOnce(new Response(null, { status }))
  await click("Copy")
  await screen.findByRole("alert")
  expect(screen.queryByRole("tree")).toBeNull()
  expect(screen.queryByText("Original lines")).toBeNull()
  expect(Boolean(screen.queryByRole("button", { name: "Reload artifact" }))).toBe(status === 409)
})

it("terminates the worker on cancel and unmount, retrying a failed first read", async () => {
  const { file, click, fetch, openSource, user } = start('[{"a":true}]')
  fetch.mockResolvedValueOnce(new Response(null, { status: 503 }))
  const { unmount } = render(<JSONReader file={file} focus={false} openSource={openSource} />)
  await screen.findByRole("button", { name: "Retry" })
  expect(lines()).toEqual(["[", "{…}1 key", "]"])
  fetch.mockImplementation(() => new Promise<Response>(() => {}))
  await click("Retry")
  await user.keyboard("{Escape}")
  expect(screen.queryByRole("progressbar")).toBeNull()
  expect(terminate).toHaveBeenCalledTimes(2)
  await click("Expand all")
  unmount()
  expect(terminate).toHaveBeenCalledTimes(3)
})

it("refuses oversized root copies without fetching or writing partial data", async () => {
  const { file, click, fetch, write, openSource } = start(
    '[{"large":"' + "z".repeat(1 << 20) + '"}]',
  )
  render(<JSONReader file={file} focus={false} openSource={openSource} />)
  await click("More file tools")
  await click("Copy value")
  await screen.findByText(/1 MiB/)
  expect(fetch).not.toHaveBeenCalled()
  expect(write).not.toHaveBeenCalled()
  expect(screen.getByRole("tree")).toBeTruthy()
})
