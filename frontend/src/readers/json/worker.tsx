import { copyText } from "../../../../internal/ui/static/js/clipboard.js"
import { useCallback, useLayoutEffect, useRef, useState } from "react"
import { z } from "zod"
import { Button } from "@/components/ui/button"
import type { JSONInfo, Cursor, Row, ViewCursor } from "./schema"

import { useFileRevoke } from "../access"

export type Mode = "formatted" | "minified"
type Copy =
  | { type: "value"; start: number; end: number }
  | { type: "pointer"; path: Row[] }
  | { type: "view"; mode: Mode; all: true }
type Operation =
  | Copy
  | {
      type: "children" | "expand"
      parentKind: string
      parentStart: number
      cursor?: Cursor
      limit?: number
    }
  | { type: "find"; query: string; ordinal: number }
  | { type: "view"; mode: Mode; cursor: ViewCursor }

class ReadError extends Error {
  constructor(
    reason = "retry",
    readonly status = 0,
  ) {
    super(reason)
  }
}
const message = z.discriminatedUnion("type", [
  z.object({ type: z.literal("progress"), offset: z.int() }),
  z.object({ type: z.literal("result") }),
  z.object({ type: z.literal("error"), status: z.int(), reason: z.string() }),
])

function read(
  file: JSONInfo,
  operation: Operation,
  signal: AbortSignal,
  progress: (offset: number) => void,
) {
  return new Promise<unknown>((resolve, reject) => {
    const worker = new Worker(file.workerUrl, { type: "module" })
    function dispose() {
      signal.removeEventListener("abort", abort)
      worker.onmessage = null
      worker.onerror = null
      worker.onmessageerror = null
      worker.terminate()
    }
    function abort() {
      dispose()
      reject(signal.reason)
    }
    function fail(error: ReadError) {
      dispose()
      reject(error)
    }
    signal.addEventListener("abort", abort, { once: true })
    worker.onmessage = ({ data }: MessageEvent<unknown>) => {
      if (signal.aborted) return
      const result = message.safeParse(data)
      if (!result.success) return fail(new ReadError())
      const response = result.data
      if (response.type === "progress") return progress(response.offset)
      if (response.type === "error") return fail(new ReadError(response.reason, response.status))
      dispose()
      resolve(data)
    }
    worker.onerror = worker.onmessageerror = () => fail(new ReadError())
    try {
      worker.postMessage({
        ...operation,
        url: new URL(file.originalUrl, location.href).href,
        size: file.sizeBytes,
      })
    } catch {
      fail(new ReadError())
    }
  })
}

async function writeClipboard(text: Promise<string>, signal: AbortSignal) {
  const clipboard = navigator.clipboard
  // Safari needs write() during activation, before the authorized read finishes.
  if (typeof ClipboardItem === "function" && clipboard?.write) {
    const blob = text.then((value) => {
      signal.throwIfAborted()
      return new Blob([value], { type: "text/plain" })
    })
    const write = (async () => clipboard.write([new ClipboardItem({ "text/plain": blob })]))()
    const [read, written] = await Promise.allSettled([blob, write])
    if (read.status === "rejected") throw read.reason
    if (written.status === "rejected") throw new ReadError("clipboard")
  } else {
    const value = await text
    signal.throwIfAborted()
    try {
      await copyText(value, document.activeElement ?? undefined)
    } catch {
      throw new ReadError("clipboard")
    }
  }
}

type Task = { controller: AbortController; trigger: Element | null }
type Feedback = { label: string; offset?: number; retry?: () => void }

export function useWorker(file: JSONInfo) {
  const revoke = useFileRevoke()
  const task = useRef<Task | null>(null)
  const [feedback, setFeedback] = useState<Feedback>({ label: "" })

  const stop = useCallback((label = "") => {
    task.current?.controller.abort()
    task.current = null
    setFeedback({ label })
  }, [])
  const cancel = useCallback(() => {
    const trigger = task.current?.trigger
    stop("Canceled.")
    if (trigger instanceof HTMLElement && trigger.isConnected) trigger.focus()
  }, [stop])
  useLayoutEffect(() => {
    function escape(event: KeyboardEvent) {
      if (task.current && event.key === "Escape") {
        event.preventDefault()
        event.stopPropagation()
        cancel()
      }
    }
    function hide() {
      stop()
    }
    window.addEventListener("pagehide", hide)
    window.addEventListener("keydown", escape, true)
    return () => {
      window.removeEventListener("pagehide", hide)
      window.removeEventListener("keydown", escape, true)
      task.current?.controller.abort()
    }
  }, [cancel, stop])

  async function run<T>(
    label: string,
    operation: Operation,
    schema: z.ZodType<T>,
    finish: (answer: T) => string,
    { clipboardText, quiet }: { clipboardText?: (answer: T) => string; quiet?: boolean } = {},
  ) {
    stop()
    const controller = new AbortController()
    const { signal } = controller
    task.current = { controller, trigger: document.activeElement }
    const progress = (offset: number) => setFeedback({ label, offset })
    // A quiet job, the first expansion, reports only its failure.
    if (!quiet) progress(0)
    try {
      const result = read(file, operation, signal, quiet ? () => {} : progress).then((data) => schema.parse(data))
      if (clipboardText) await writeClipboard(result.then(clipboardText), signal)
      const answer = await result
      if (!signal.aborted) setFeedback({ label: finish(answer) })
    } catch (error) {
      if (signal.aborted) return
      if (error instanceof ReadError && [401, 403, 404, 409].includes(error.status))
        revoke(error.status)
      else if (error instanceof ReadError && error.message === "copy-limit")
        stop(
          "This selection exceeds the 1 MiB copy limit. Download the original or choose a smaller value.",
        )
      else if (error instanceof ReadError && error.message === "clipboard")
        stop("Clipboard access failed. Download the original or select the visible text.")
      else
        setFeedback({
          label: "The file could not be read. Try again.",
          retry: () => run(label, operation, schema, finish, { clipboardText }),
        })
    } finally {
      if (!signal.aborted) task.current = null
    }
  }
  const busy = feedback.offset !== undefined
  const activity = (
    <div className="text-file__activity json-file__activity">
      <span role="status" data-json-status="">
        {feedback.label}
      </span>
      {busy && (
        <>
          <progress
            aria-label="JSON operation progress"
            max={file.sizeBytes}
            value={feedback.offset}
          />
          <Button variant="quiet" onClick={cancel}>
            Cancel
          </Button>
        </>
      )}
      {feedback.retry && (
        <Button variant="quiet" onClick={feedback.retry}>
          Retry
        </Button>
      )}
    </div>
  )
  function copy(operation: Copy, success: string) {
    return run(
      "Preparing clipboard…",
      operation,
      z.object({ text: z.string() }),
      () => success,
      { clipboardText: (answer) => answer.text },
    )
  }
  return { activity, busy, run, copy, stop }
}
