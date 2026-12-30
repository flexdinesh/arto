import { copyText } from "../../../../internal/ui/static/js/clipboard.js"
import { z } from "zod"
import { count, preview, sheet, type CSVInfo, type Page } from "./schema"

// csv-worker.js owns parsing, range reads, access checks and result ordering.
export type Criteria = {
  hasHeader: boolean
  find: string
  filters: { column: number; query: string }[]
  sort: {
    column: number
    mode: "text" | "numeric"
    direction: "asc" | "desc"
  } | null
}
export type Position = { rowStart: number; columnStart: number }
export type Bounds = Position & { rowEnd: number; columnEnd: number }
export type Point = { row: number; column: number }
export type Inspection = { record: number; column: number; offset: number }
const inspected = preview.extend({ nextOffset: count.nullable() }).nullable()
const copied = z.object({ text: z.string(), risk: z.boolean() })
const reply = z.discriminatedUnion("type", [
  z.object({ id: count, type: z.literal("result"), result: z.unknown() }),
  z.object({ id: count, type: z.literal("error"), reason: z.string() }),
  z.object({
    id: count,
    type: z.literal("progress"),
    phase: z.enum(["load", "filter", "sort", "copy"]),
    loaded: count,
    total: count,
  }),
])
export type Progress = Extract<z.infer<typeof reply>, { type: "progress" }>

export class SheetWorker {
  private worker?: Worker
  private sequence = 0
  private criteria?: Criteria

  constructor(
    private file: CSVInfo,
    private progress: (p: Progress) => void,
  ) {}

  dispose() {
    this.worker?.terminate()
    this.worker = undefined
    this.criteria = undefined
  }

  private request<T>(signal: AbortSignal, job: object, schema: z.ZodType<T>) {
    return new Promise<T>((resolve, reject) => {
      signal.throwIfAborted()
      const worker = this.worker
      if (!worker) throw new Error("retry")
      const id = ++this.sequence
      const abort = () => {
        finish()
        reject(signal.reason)
      }
      signal.addEventListener("abort", abort, { once: true })
      const finish = () => {
        signal.removeEventListener("abort", abort)
        worker.onmessage = worker.onerror = worker.onmessageerror = null
      }
      const fail = (event: Event) => {
        event.preventDefault()
        finish()
        reject(new Error("retry"))
      }
      worker.onerror = fail
      worker.onmessageerror = fail
      worker.onmessage = (event: MessageEvent<unknown>) => {
        const data = reply.safeParse(event.data)
        if (!data.success) {
          finish()
          reject(data.error)
          return
        }
        const message = data.data
        if (message.id !== id) return
        if (message.type === "progress") return this.progress(message)
        finish()
        if (message.type === "error") return reject(new Error(message.reason))
        const value = schema.safeParse(message.result)
        if (value.success) resolve(value.data)
        else reject(value.error)
      }
      worker.postMessage({ id, ...job })
    })
  }

  // After cancellation or a transient failure, rebuild the exact view before
  // using coordinates from a filtered or sorted selection.
  async view(signal: AbortSignal, criteria: Criteria, { rowStart, columnStart }: Position) {
    signal.throwIfAborted()
    if (!this.worker) {
      this.worker = new Worker(this.file.workerUrl, { type: "module" })
      await this.request(
        signal,
        {
          type: "init",
          url: new URL(this.file.originalUrl, location.href).href,
          size: this.file.sizeBytes,
        },
        z.unknown(),
      )
    }
    const job = this.criteria === criteria ? { type: "page" } : { type: "view", ...criteria }
    const page = await this.request(signal, { ...job, rowStart, columnStart }, sheet)
    this.criteria = criteria
    return page
  }

  async inspect(signal: AbortSignal, criteria: Criteria, page: Page, point: Inspection) {
    if (this.criteria !== criteria) await this.view(signal, criteria, page)
    return this.request(signal, { type: "inspect", ...point }, inspected)
  }

  async copy(signal: AbortSignal, criteria: Criteria, page: Page, bounds: Bounds) {
    if (this.criteria !== criteria) await this.view(signal, criteria, page)
    return this.request(signal, { type: "copy", ...bounds }, copied)
  }
}

// Begin the clipboard write in the click handler. A rejected promise never
// releases text to the clipboard, including while confirmation is outstanding.
export async function writeSelection(text: Promise<string>) {
  void text.catch(() => {})
  try {
    if (typeof ClipboardItem === "function" && navigator.clipboard?.write) {
      const plain = text.then((value) => new Blob([value], { type: "text/plain" }))
      void plain.catch(() => {})
      await navigator.clipboard.write([new ClipboardItem({ "text/plain": plain })])
    } else {
      const value = await text
      await copyText(value, document.activeElement ?? undefined)
    }
    return "Selection copied."
  } catch {
    return "Clipboard access failed. Select the cell text in the inspector or download the original."
  }
}
