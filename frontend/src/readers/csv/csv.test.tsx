// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest"
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { CSVWorker } from "../../../../internal/ui/static/js/csv-worker.js"
import { FileAccess } from "../access"
import { CSVReader } from "./index"
import { csvInfo, type Page } from "./schema"

// Exercise the shipped parser, access checks and operations in-process. Only
// replace the browser's worker transport and network.
const terminate = vi.fn()
class WorkerPort {
  private engine = new CSVWorker()
  onmessage?: (event: MessageEvent<unknown>) => void
  terminate = terminate
  async postMessage(job: { id: number }) {
    const { id } = job
    try {
      const result = await this.engine.request(job)
      this.onmessage?.(new MessageEvent("message", { data: { id, type: "result", result } }))
    } catch (error) {
      const reason = error instanceof Error ? error.message : "retry"
      this.onmessage?.(new MessageEvent("message", { data: { id, type: "error", reason } }))
    }
  }
}

const cell = (text: string) => ({ text, more: false })
const pending = { text: "", more: false, pending: true }
function preview(
  headers: string[],
  rows: Page["rows"][number]["cells"][],
  total = rows.length,
  columns = headers.length,
): Page {
  return {
    total,
    matched: total,
    columns,
    hasHeader: true,
    columnStart: 0,
    rowStart: 0,
    headers: headers.map(cell),
    rows: rows.map((cells, i) => ({ record: i + 2, cells })),
  }
}

const file = csvInfo.parse({
  sheet: preview(["item"], [[cell("pear")]]),
  format: "csv",
  name: "test.csv",
  sizeBytes: 1,
  lines: 1,
  workerUrl: "/static/js/csv-worker.js?v=abc123",
  originalUrl: "/_/files/one/2/original",
  pageUrl: "/_/files/one/2/page",
  hasHeader: true,
  raggedRecords: 0,
  formulaCells: 0,
})
beforeEach(() => {
  vi.stubGlobal("isSecureContext", true)
  terminate.mockClear()
  vi.stubGlobal("Worker", WorkerPort)
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }))
  vi.stubGlobal("ClipboardItem", undefined)
  // jsdom omits scrolling and the native dialog lifecycle.
  HTMLElement.prototype.scrollIntoView = vi.fn()
  HTMLElement.prototype.scrollTo = vi.fn()
  HTMLDialogElement.prototype.showModal = function () {
    this.open = true
  }
  HTMLDialogElement.prototype.close = function () {
    this.open = false
  }
})
afterEach(() => {
  cleanup()
  history.replaceState(null, "", "/")
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

function start(source: string, sheet = file.sheet, protectedView = false) {
  const user = userEvent.setup()
  const write = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue(undefined)
  const sizeBytes = new TextEncoder().encode(source).length
  const access = vi.fn(async () => new Response(null, { status: 200 }))
  const fetch = vi.fn(async (_url: string, options: RequestInit) => {
    if (options.method === "HEAD") return access()
    return new Response(source, {
      status: 206,
      headers: { "Content-Range": "bytes 0-" + (sizeBytes - 1) + "/" + sizeBytes },
    })
  })
  vi.stubGlobal("fetch", fetch)
  const reader = (
    <CSVReader
      focus={false}
      file={csvInfo.parse({ ...file, sizeBytes, sheet })}
      openSource={vi.fn()}
    />
  )
  const result = render(
    protectedView ? (
      <FileAccess>
        <button>Download</button>
        {reader}
      </FileAccess>
    ) : (
      reader
    ),
  )
  return { user, fetch, access, write, ...result }
}

it("rejects untrusted worker URLs and endpoints for a different revision", () => {
  expect(
    csvInfo.safeParse({ ...file, workerUrl: "//elsewhere.example/csv-worker.js?v=abc123" }).success,
  ).toBe(false)
  expect(csvInfo.safeParse({ ...file, pageUrl: "/_/files/one/3/page" }).success).toBe(false)
})

it("bounds both axes and keeps a keyboard selection across windows", async () => {
  const row = (r: number) => Array.from({ length: 13 }, (_, c) => r + "." + c)
  const source = Array.from({ length: 34 }, (_, r) => row(r).join(",")).join("\n")
  const sheet = preview(
    row(0).slice(0, 12),
    Array.from({ length: 32 }, (_, i) =>
      row(i + 1)
        .slice(0, 12)
        .map(cell),
    ),
    33,
    13,
  )
  const { user, write, fetch } = start(source, sheet)
  const grid = screen.getByRole("grid")
  expect(grid.querySelectorAll("tbody tr")).toHaveLength(32)
  expect(grid.querySelectorAll("tbody td")).toHaveLength(32 * 12)
  act(() => screen.getByText("32.11").closest("button")?.focus())
  expect(fetch).not.toHaveBeenCalled()
  await user.keyboard("{Shift>}{ArrowRight}{ArrowDown}{/Shift}")
  expect(fetch).toHaveBeenCalledWith(
    new URL(file.originalUrl, location.origin).href,
    expect.objectContaining({
      credentials: "same-origin",
      cache: "no-store",
      mode: "same-origin",
      headers: { Range: "bytes=0-" + (source.length - 1) },
    }),
  )
  await waitFor(() => expect(document.activeElement?.textContent).toBe("33.12"))
  expect(grid.querySelectorAll("tbody td")).toHaveLength(1)
  await user.keyboard("{Control>}c{/Control}")
  await waitFor(() => expect(write).toHaveBeenCalledWith("32.11\t32.12\n33.11\t33.12"))
  await user.click(screen.getByText("Previous rows"))
  expect(await screen.findByText("1.12")).toBeTruthy()
})

it("combines literal find and column filters, sorts numbers, and inspects original records", async () => {
  const { user } = start(
    "name,count\nfox,10\nfox,2\nfox,3\nwolf,2",
    preview(
      ["name", "count"],
      [
        ["fox", "10"],
        ["fox", "2"],
        ["fox", "3"],
        ["wolf", "2"],
      ].map((row) => row.map(cell)),
    ),
  )
  await screen.findByRole("grid")
  const click = async (name: string) => user.click(screen.getByRole("button", { name }))
  await click("Filter")
  await user.type(screen.getByLabelText("Column"), "a")
  await user.type(screen.getByLabelText("Contains"), "fox")
  await click("Apply filter")
  await click("Sort")
  await user.type(screen.getByLabelText("Column"), "B")
  await user.selectOptions(screen.getByLabelText("Values"), "numeric")
  await click("Apply sort")
  expect(screen.getAllByRole("rowheader").map((node) => node.textContent)).toEqual(["3", "4", "2"])
  await click("Find")
  await user.type(screen.getByRole("searchbox"), "2{Enter}")
  expect(screen.getAllByRole("rowheader")).toHaveLength(1)
  await user.click(screen.getByRole("button", { name: "fox" }))
  expect((await screen.findByRole("region", { name: "Cell inspector" })).textContent).toContain(
    "Record 3",
  )
  await click("Clear all")
  await click("More file tools")
  await click("Show header as data")
  expect(screen.getAllByRole("rowheader")).toHaveLength(5)
  expect(screen.queryByRole("region", { name: "Cell inspector" })).toBeNull()
})

it("continues long values and distinguishes missing and empty fields", async () => {
  const { user } = start(
    "A,B\n" + "x".repeat(32768) + "end,\nmissing",
    preview(
      ["A", "B"],
      [
        [{ text: "x".repeat(96), more: true }, cell("")],
        [cell("missing"), null],
      ],
    ),
  )
  await screen.findByRole("grid")
  await user.click(screen.getByText("Continues"))
  await user.click(await screen.findByRole("button", { name: "Continue cell" }))
  const inspector = screen.getByRole("region", { name: "Cell inspector" })
  expect(document.activeElement).toBe(inspector)
  expect(within(inspector).getByText("end")).toBeTruthy()
  await user.click(screen.getByText("Missing"))
  expect(within(inspector).getByText("Missing cell")).toBeTruthy()
  await user.click(screen.getByText("Empty"))
  expect(within(inspector).getByText("Empty cell")).toBeTruthy()
})

it("rechecks access after formula confirmation and clears revoked content", async () => {
  const { user, write, access } = start("expr\n=1+1", preview(["expr"], [[cell("=1+1")]]))
  await user.click(await screen.findByText("=1+1"))
  await user.click(screen.getByText("Copy cell"))
  expect(write).not.toHaveBeenCalled()
  await user.click(within(await screen.findByRole("dialog")).getByText("Cancel"))
  expect(write).not.toHaveBeenCalled()
  await user.click(screen.getByText("Copy cell"))
  await user.click(await screen.findByText("Copy anyway"))
  expect(write).toHaveBeenCalledWith("=1+1")
  write.mockClear()
  await user.click(screen.getByText("Copy cell"))
  access.mockResolvedValueOnce(new Response(null, { status: 404 }))
  await user.click(await screen.findByText("Copy anyway"))
  expect(await screen.findByText(/no longer available/)).toBeTruthy()
  expect(screen.queryByText("=1+1")).toBeNull()
  expect(screen.queryByRole("grid")).toBeNull()
  expect(write).not.toHaveBeenCalled()
  expect(terminate).toHaveBeenCalledOnce()
})

it("cancels in-flight work, recovers on a fresh worker and disposes on unmount", async () => {
  const { access, user, unmount } = start("item\npear")
  await screen.findByRole("grid")
  let finish = () => {}
  access.mockImplementationOnce(
    () =>
      new Promise<Response>((resolve) => {
        finish = () => resolve(new Response(null, { status: 404 }))
      }),
  )
  await user.click(screen.getByText("pear"))
  await user.click(await screen.findByText("Cancel"))
  expect(terminate).toHaveBeenCalledOnce()
  await user.click(screen.getByText("pear"))
  expect(await screen.findByRole("region", { name: "Cell inspector" })).toBeTruthy()
  await act(async () => finish())
  expect(screen.getByRole("grid")).toBeTruthy()
  unmount()
  expect(terminate).toHaveBeenCalledTimes(2)
})

it("offers retry on temporary failures and requires reload on version conflict", async () => {
  history.replaceState(
    null,
    "",
    "/p/item?focus=1&file_version=2&line=2&offset=42&back=1&end=12&tail=1#file-line",
  )
  const { access } = start("item\npear")
  await screen.findByRole("grid")
  access.mockResolvedValueOnce(new Response(null, { status: 503 }))
  fireEvent.click(screen.getByText("pear"))
  const retry = await screen.findByText("Retry")
  access.mockResolvedValueOnce(new Response(null, { status: 409 }))
  fireEvent.click(retry)
  const reload = await screen.findByRole("link", { name: "Reload artifact" })
  expect(reload.getAttribute("href")).toBe("/p/item?focus=1#file-line")
  expect(screen.queryByRole("grid")).toBeNull()
  expect(screen.queryByText("Retry")).toBeNull()
})

it("waits for explicit continuation when the preview ends inside the header", async () => {
  const header = "h".repeat(60 << 10)
  const sheet = {
    ...preview(["A", "B"], [], 1),
    headers: [{ text: header.slice(0, 96), more: true }, pending],
  }
  const { user, fetch, access } = start(header + ",label\npear,1", sheet)
  expect(screen.getByText("Pending")).toBeTruthy()
  expect(screen.queryByText("pear")).toBeNull()
  expect(fetch).not.toHaveBeenCalled()
  await user.click(screen.getByText("Continue sheet"))
  expect(await screen.findByText("pear")).toBeTruthy()
  expect(screen.getByText("label")).toBeTruthy()
  expect(screen.queryByText("Pending")).toBeNull()
  expect(screen.queryByText("Continue sheet")).toBeNull()
  expect(access).toHaveBeenCalledOnce()
})

it("rechecks access before revealing pending data and revokes the entire protected view", async () => {
  const value = "v".repeat(60 << 10)
  const sheet = preview(["A", "B"], [[{ text: value.slice(0, 96), more: true }, pending]], 2)
  const { user, access, fetch } = start("A,B\n" + value + ",secret\nlast", sheet, true)
  expect(screen.getByText("Download")).toBeTruthy()
  expect(screen.queryByText("Missing")).toBeNull()
  expect(fetch).not.toHaveBeenCalled()
  access.mockResolvedValueOnce(new Response(null, { status: 404 }))
  await user.click(screen.getByText("Pending"))
  expect(await screen.findByRole("alert")).toBeTruthy()
  expect(screen.queryByRole("grid")).toBeNull()
  expect(screen.queryByText("Download")).toBeNull()
  expect(screen.queryByText("secret")).toBeNull()
})
