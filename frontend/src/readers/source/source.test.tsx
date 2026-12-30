// @vitest-environment jsdom
import { FileAccess } from "../access"
import { useState } from "react"
import { afterEach, expect, it, vi } from "vitest"
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { QueryClientProvider } from "@tanstack/react-query"
import { createNavigationClient } from "@/api/navigation"
import { CopyFile, SourceViewer } from "./index"
import type { JSONInfo } from "../json/schema"

const session = {
  userId: "reader",
  teamId: "team",
  displayName: "Reader",
  home: "/",
  local: false,
  admin: false,
  teamsEnabled: false,
  teams: [],
}
const downloadUrl = "/_/files/item/1/original"
const source = "/_/api/v1/artifacts/item/source"
const next = "file_version=1&offset=42&view=source"
const first = {
  facts: "2 lines · 48 B",
  startsInsideLine: false,
  continues: false,
  lines: [{ number: 1, html: '<span class="k">&lt;script&gt;</span>' }],
  previous: "",
  next,
}

// jsdom does not implement the native dialog methods.
HTMLDialogElement.prototype.showModal = function () {
  this.open = true
}
HTMLDialogElement.prototype.close = function () {
  this.open = false
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

function setup({
  formulaCells = 0,
  query = "",
  json,
}: {
  formulaCells?: number
  query?: string
  json?: JSONInfo
} = {}) {
  const user = userEvent.setup()
  const client = createNavigationClient(vi.fn())
  function Reader() {
    const [open, setOpen] = useState(false)
    const [page, setPage] = useState(query)
    return (
      <>
        <button onClick={() => setOpen(true)}>View source</button>
        {open && (
          <SourceViewer
            session={session}
            id="item"
            format={json ? "json" : "csv"}
            json={json}
            title="Report"
            downloadUrl={downloadUrl}
            formulaCells={formulaCells}
            query={page}
            onPage={setPage}
            onClose={() => setOpen(false)}
          />
        )}
      </>
    )
  }
  render(
    <QueryClientProvider client={client}>
      <FileAccess>
        <Reader />
      </FileAccess>
    </QueryClientProvider>,
  )
  return { user, opener: screen.getByRole("button", { name: "View source" }) }
}

it("pages escaped source by keyboard, then cancels back to the opener", async () => {
  const request = vi.fn(async (path: string) => {
    if (path === source) return Response.json({ ...first, continues: true })
    if (path === source + "?" + next)
      return Response.json({
        ...first,
        lines: [{ number: 2, html: "second" }],
        startsInsideLine: true,
        previous: "offset=0",
        next: "",
      })
    return new Response(null, { status: 404 })
  })
  vi.stubGlobal("fetch", request)
  const { user, opener } = setup()
  await user.click(opener)
  const dialog = screen.getByRole("dialog", { name: "Source of Report" })
  const lines = await screen.findByRole("region", { name: "CSV source" })
  expect(lines.textContent).toBe("<script>\n")
  expect(screen.getByText("Line continues on the next page.")).toBeTruthy()
  expect(screen.getByRole("link", { name: "Download" }).getAttribute("href")).toBe(downloadUrl)
  const link = screen.getByRole("link", { name: "Next page" })
  link.focus()
  await user.keyboard("{Enter}")
  await screen.findByRole("link", { name: "Previous page" })
  expect(screen.getByRole("region").textContent).toBe("second\n")
  expect(screen.getByText("This page starts within a line.")).toBeTruthy()
  expect(document.activeElement).toBe(dialog)
  expect(fireEvent(dialog, new Event("cancel", { cancelable: true }))).toBe(false)
  expect(screen.queryByRole("dialog")).toBeNull()
  expect(document.activeElement).toBe(opener)
})

it("recovers an invalid cursor and rejects malformed responses without rendering partial data", async () => {
  const request = vi
    .fn()
    .mockResolvedValueOnce(new Response(null, { status: 400 }))
    .mockResolvedValueOnce(Response.json({ ...first, next: 42 }))
    .mockResolvedValueOnce(Response.json(first))
  vi.stubGlobal("fetch", request)
  const { user, opener } = setup({ query: "offset=999" })
  await user.click(opener)
  await user.click(await screen.findByRole("button", { name: "First page" }))
  await screen.findByRole("alert")
  expect(screen.queryByRole("region")).toBeNull()
  await user.click(await screen.findByRole("button", { name: "Try again" }))
  await screen.findByRole("region")
  expect(request.mock.calls.map(([url]) => url)).toEqual([source + "?offset=999", source, source])
})

it("removes the JSON reader and viewer together if a later page loses access", async () => {
  const request = vi
    .fn()
    .mockResolvedValueOnce(Response.json(first))
    .mockResolvedValueOnce(new Response(null, { status: 404 }))
  vi.stubGlobal("fetch", request)
  const { user, opener } = setup({
    json: {
      format: "json",
      name: "report.json",
      sizeBytes: 48,
      lines: 2,
      depth: 1,
      originalUrl: downloadUrl,
      pageUrl: "/_/files/item/1/page",
      workerUrl: "/static/js/json-worker.js?v=abc",
      initial: {
        root: { kind: "array", index: 0, entry: 0, start: 0, end: 48, count: 0 },
        rows: [],
      },
    },
  })
  await user.click(opener)
  await user.click(await screen.findByRole("link", { name: "Next page" }))
  await screen.findByRole("alert")
  expect(screen.queryByRole("dialog")).toBeNull()
  expect(opener.isConnected).toBe(false)
})

it("requires confirmation before copying or downloading formula-like cells", async () => {
  const request = vi.fn(async () => Response.json(first))
  vi.stubGlobal("fetch", request)
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(false)
  const { user, opener } = setup({ formulaCells: 1 })
  await user.click(opener)
  await user.click(await screen.findByRole("button", { name: "Copy" }))
  expect(fireEvent.click(screen.getByRole("link", { name: "Download" }))).toBe(false)
  expect(confirm).toHaveBeenCalledTimes(2)
  expect(request).toHaveBeenCalledTimes(1)
  await user.click(screen.getByRole("button", { name: "Close source" }))
  expect(document.activeElement).toBe(opener)
})

it("starts the clipboard write during activation and waits for the entire attachment", async () => {
  const user = userEvent.setup()
  let resolve: (response: Response) => void = () => {
    throw new Error("Unexpected download")
  }
  const download = new Promise<Response>((done) => {
    resolve = done
  })
  const request = vi.fn(() => download)
  vi.stubGlobal("fetch", request)
  let data: Promise<Blob> | undefined
  vi.stubGlobal(
    "ClipboardItem",
    class {
      constructor(items: { "text/plain": Promise<Blob> }) {
        data = items["text/plain"]
      }
    },
  )
  const write = vi.spyOn(navigator.clipboard, "write").mockImplementation(async () => {
    await data
  })
  render(<CopyFile downloadUrl={downloadUrl} stored />)
  const copy = screen.getByRole("button", { name: "Copy file" })
  await user.click(copy)
  expect(write).toHaveBeenCalledTimes(1)
  expect(data).toBeInstanceOf(Promise)
  await user.click(copy)
  expect(request).toHaveBeenCalledTimes(1)
  resolve(
    new Response("full,original\r\n", {
      headers: { "Content-Disposition": 'attachment; filename="report.csv"' },
    }),
  )
  await screen.findByRole("button", { name: "Copied" })
  expect(await (await data)?.text()).toBe("full,original\r\n")
})

it.each(["source", "copy"])("clears the CSV reader when %s is denied", async (action) => {
  vi.stubGlobal(
    "fetch",
    vi
      .fn()
      .mockResolvedValueOnce(Response.json(first))
      .mockResolvedValueOnce(new Response(null, { status: 403 })),
  )
  const { user, opener } = setup()
  await user.click(opener)
  await user.click(
    await (action === "copy"
      ? screen.findByRole("button", { name: "Copy" })
      : screen.findByRole("link", { name: "Next page" })),
  )
  expect((await screen.findByRole("alert")).textContent).toContain("unavailable")
  expect(opener.isConnected).toBe(false)
  expect(screen.queryByRole("dialog")).toBeNull()
})

it.each(["unmount", "pagehide", "replacement"])("aborts a pending copy on %s", async (reason) => {
  const user = userEvent.setup()
  const fetchFile = vi.fn(
    (_url: string, init: RequestInit) =>
      new Promise<Response>((_, reject) => {
        init.signal?.addEventListener("abort", () => reject(init.signal?.reason))
      }),
  )
  vi.stubGlobal("fetch", fetchFile)
  const view = render(<CopyFile downloadUrl={downloadUrl} stored />)
  await user.click(screen.getByRole("button", { name: "Copy file" }))
  const signal = fetchFile.mock.calls[0]?.[1].signal
  expect(signal?.aborted).toBe(false)
  if (reason === "unmount") view.unmount()
  else if (reason === "pagehide") window.dispatchEvent(new PageTransitionEvent("pagehide"))
  else view.rerender(<CopyFile downloadUrl="/_/files/item/2/original" stored />)
  expect(signal?.aborted).toBe(true)
})

it("refuses non-attachments and counts actual stored bytes before fallback copy", async () => {
  const user = userEvent.setup()
  vi.stubGlobal("ClipboardItem", undefined)
  vi.stubGlobal("isSecureContext", true)
  const write = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue()
  const headers = { "Content-Disposition": "attachment" }
  const request = vi
    .fn()
    .mockResolvedValueOnce(new Response("Please sign in"))
    .mockResolvedValueOnce(new Response("雪".repeat(350000), { headers }))
    .mockResolvedValueOnce(new Response("a".repeat(1 << 20), { headers }))
  vi.stubGlobal("fetch", request)
  render(<CopyFile downloadUrl={downloadUrl} stored />)
  const button = screen.getByRole("button", { name: "Copy file" })
  await user.click(button)
  await screen.findByRole("button", { name: "Copy failed" })
  await user.click(button)
  await waitFor(() => expect(button.getAttribute("aria-busy")).toBe("false"))
  expect(write).not.toHaveBeenCalled()
  await user.click(button)
  await screen.findByRole("button", { name: "Copied" })
  expect(write.mock.calls[0]?.[0].length).toBe(1 << 20)
})
