import { copyText } from "../../../../internal/ui/static/js/clipboard.js"
import { z } from "zod"
import { request, RequestError } from "@/api/client"
import { bounds, page, type TextInfo } from "./schema"

export type Position = Partial<
  Record<
    "offset" | "back" | "end" | "line" | "tail" | "select" | "from" | "through",
    number | string
  >
>
const sourceKeys = ["line", "offset", "back", "end", "tail"]
export function sourcePosition(url: URL): Position {
  return Object.fromEntries([...url.searchParams].filter(([key]) => sourceKeys.includes(key)))
}

// "from" belongs to the library on /p/, but to a context window on /page.
export function sourceLink(current: URL, focus: boolean, position?: Position, version?: string) {
  const url = new URL(current.pathname, current.href)
  const from = current.searchParams.get("from")
  if (from) url.searchParams.set("from", from)
  if (focus) url.searchParams.set("focus", "1")
  if (position && version) {
    url.searchParams.set("file_version", version)
    for (const [key, value] of Object.entries(position)) {
      if (sourceKeys.includes(key)) url.searchParams.set(key, String(value))
    }
    url.hash = "file-line"
  }
  return url.pathname + url.search + url.hash
}

export function readPage(file: TextInfo, position: Position, signal: AbortSignal) {
  const query = new URLSearchParams()
  for (const [key, value] of Object.entries(position)) query.set(key, String(value))
  return request(file.pageUrl + (query.size ? "?" + query : ""), page, signal)
}

export type Action = {
  signal: AbortSignal
  progress: (value: number, max?: number) => void
}
type Operation =
  | { operation: "copy"; start: number; end: number }
  | { operation: "filter"; start: number; levels: number }
  | { operation: "find"; ordinal: number; query: string; caseSensitive: boolean; levels: number }

const message = z.union([
  z.object({ progress: z.int() }),
  z.object({ failure: z.string() }),
  z.object({ result: z.unknown() }),
])

export function runWorker<T>(
  file: TextInfo,
  action: Action,
  operation: Operation,
  schema: z.ZodType<T>,
): Promise<T> {
  return new Promise((resolve, reject) => {
    const { signal } = action
    signal.throwIfAborted()
    const worker = new Worker(file.workerUrl, { type: "module" })
    function close() {
      worker.onmessage = worker.onmessageerror = worker.onerror = null
      worker.terminate()
      signal.removeEventListener("abort", abort)
    }
    function abort() {
      close()
      reject(signal.reason)
    }
    signal.addEventListener("abort", abort)
    worker.onmessage = (event: MessageEvent<unknown>) => {
      const data = message.safeParse(event.data).data
      if (data && "progress" in data) return action.progress(data.progress)
      close()
      if (data && "result" in data) {
        const result = schema.safeParse(data.result)
        if (result.success) return resolve(result.data)
      }
      const reason = data && "failure" in data ? data.failure : "retry"
      reject(new RequestError(reason === "stale" ? 409 : reason === "unavailable" ? 404 : 503))
    }
    worker.onmessageerror = worker.onerror = () => {
      close()
      reject(new RequestError(503))
    }
    try {
      worker.postMessage({
        ...operation,
        url: new URL(file.originalUrl, location.href).href,
        size: file.sizeBytes,
        levelsURL: file.levelsUrl ? new URL(file.levelsUrl, location.href).href : undefined,
        lines: file.lines,
      })
    } catch (error) {
      close()
      reject(error)
    }
  })
}

export type CopyRange = { start: number; end: number } | { first: number; last: number }
export class CopyLimit extends Error {}
const copyLimit = 1024 * 1024

async function copyBytes(file: TextInfo, action: Action, range: CopyRange) {
  const { start, end } =
    "first" in range
      ? await request(
          file.pageUrl + "?bounds=" + range.first + "," + range.last,
          bounds,
          action.signal,
        )
      : range
  if (start < 0 || end > file.sizeBytes || start > end) throw new Error("Invalid copy range")
  if (end - start > copyLimit) throw new CopyLimit()
  action.progress(0, end - start)
  const bytes = await runWorker(
    file,
    action,
    { operation: "copy", start, end },
    z.instanceof(Uint8Array).refine((data) => data.byteLength === end - start),
  )
  action.signal.throwIfAborted()
  return bytes
}

export async function copyOriginal(file: TextInfo, action: Action, range: CopyRange) {
  if ("start" in range && range.end - range.start > copyLimit) throw new CopyLimit()
  const bytes = copyBytes(file, action, range)
  if (navigator.clipboard?.write && typeof ClipboardItem === "function") {
    // Request clipboard permission during the click, before the protected reads finish.
    const blob = bytes.then((data) => new Blob([new Uint8Array(data)], { type: "text/plain" }))
    void blob.catch(() => {})
    const writing = navigator.clipboard.write([new ClipboardItem({ "text/plain": blob })])
    void writing.catch(() => {})
    await bytes
    await writing
  } else {
    const data = await bytes
    action.signal.throwIfAborted()
    await copyText(new TextDecoder("utf-8", { ignoreBOM: true }).decode(data))
  }
}

function byteOffset(region: HTMLElement, node: Node, index: number) {
  const element = node instanceof Element ? node : node.parentElement
  const text = element?.closest("[data-file-text]")
  if (!text || !region.contains(text)) return
  const prefix = document.createRange()
  prefix.selectNodeContents(text)
  prefix.setEnd(node, index)
  return (
    Number(text.getAttribute("data-offset")) + new TextEncoder().encode(prefix.toString()).length
  )
}

export function selectedBytes(region: HTMLElement | null) {
  const selection = window.getSelection()
  if (!region || !selection?.rangeCount || selection.isCollapsed) return
  const range = selection.getRangeAt(0)
  const start = byteOffset(region, range.startContainer, range.startOffset)
  const end = byteOffset(region, range.endContainer, range.endOffset)
  if (start != null && end != null && start < end) return { start, end }
}
