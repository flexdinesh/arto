import { useEffect, useLayoutEffect, useRef, useState, type MouseEvent } from "react"
import { RequestError } from "@/api/client"
import { useFileRevoke } from "../access"
import { Icon } from "@/components/icons"
import { Button } from "@/components/ui/button"
import { copyText } from "../../../../internal/ui/static/js/clipboard.js"

export const maxCopyBytes = 1 << 20

export function confirmFile(formulaCells = 0) {
  return (
    formulaCells === 0 ||
    window.confirm(
      "This CSV contains formula-like cells. Spreadsheet apps may evaluate them. Continue?",
    )
  )
}

async function readFile(url: string, stored: boolean, signal: AbortSignal) {
  const response = await fetch(url, {
    signal,
    mode: "same-origin",
    redirect: "error",
    cache: "no-store",
  })
  const disposition = response.headers.get("Content-Disposition")?.split(";")[0]?.trim()
  if (
    response.status !== 200 ||
    disposition?.toLowerCase() !== "attachment" ||
    (stored && Number(response.headers.get("Content-Length")) > maxCopyBytes)
  ) {
    await response.body?.cancel()
    throw new RequestError(response.status)
  }

  // Enforce the limit on decoded bytes too, including chunked responses.
  const chunks: BlobPart[] = []
  const reader = response.body?.getReader()
  let size = 0
  while (reader) {
    const { value, done } = await reader.read()
    signal.throwIfAborted()
    if (done) break
    size += value.byteLength
    if (stored && size > maxCopyBytes) {
      await reader.cancel()
      throw new Error("File too large")
    }
    chunks.push(value)
  }
  signal.throwIfAborted()
  return new Blob(chunks, { type: "text/plain" })
}

type Props = {
  downloadUrl: string
  stored: boolean
  formulaCells?: number
  toolbar?: boolean
}

export function CopyFile(props: Props) {
  return <AttachmentCopy key={props.downloadUrl} {...props} />
}

function AttachmentCopy({ downloadUrl, stored, formulaCells, toolbar }: Props) {
  const [result, setResult] = useState("")
  const [busy, setBusy] = useState(false)
  const active = useRef<AbortController | null>(null)
  const revoke = useFileRevoke()
  useLayoutEffect(() => {
    const cancel = () => {
      active.current?.abort()
      active.current = null
    }
    window.addEventListener("pagehide", cancel)
    return () => {
      window.removeEventListener("pagehide", cancel)
      cancel()
    }
  }, [])
  useEffect(() => {
    if (!result) return
    const timer = setTimeout(() => setResult(""), 1800)
    return () => clearTimeout(timer)
  }, [result])

  async function copy(event: MouseEvent<HTMLButtonElement>) {
    if (active.current || !confirmFile(formulaCells)) return
    const controller = new AbortController()
    active.current = controller
    const { signal } = controller
    const button = event.currentTarget
    setBusy(true)
    setResult("")
    try {
      // Submit during the gesture. The browser can await the verified attachment.
      if (navigator.clipboard?.write && typeof ClipboardItem === "function") {
        const data = readFile(downloadUrl, stored, signal)
        // A browser may refuse the item without consuming its promise.
        const write = async () =>
          navigator.clipboard.write([new ClipboardItem({ "text/plain": data })])
        await Promise.all([data, write()])
      } else {
        const file = await readFile(downloadUrl, stored, signal)
        const text = await file.text()
        signal.throwIfAborted()
        await copyText(text, button)
      }
      if (!signal.aborted) setResult("Copied")
    } catch (error) {
      if (signal.aborted) return
      if (error instanceof RequestError) revoke(error.status)
      setResult("Copy failed")
    } finally {
      if (active.current === controller) {
        controller.abort()
        active.current = null
        setBusy(false)
      }
    }
  }

  return (
    <Button
      variant={toolbar ? "quiet" : "plain"}
      className={toolbar ? undefined : "menu__item"}
      aria-busy={busy}
      aria-live="polite"
      title={
        result === "Copy failed"
          ? "Copy failed. Use Download to save the file."
          : "Copy the whole file"
      }
      onClick={copy}
    >
      <Icon name={result === "Copied" ? "check" : result ? "circle-alert" : "copy"} small />
      <span className={toolbar ? "source__label" : undefined}>
        {result || (toolbar ? "Copy" : "Copy file")}
      </span>
    </Button>
  )
}
