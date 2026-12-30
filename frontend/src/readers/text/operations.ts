import { useCallback, useEffect, useRef, useState } from "react"
import { RequestError } from "@/api/client"
import { useFileRevoke } from "../access"
import { CopyLimit, type Action } from "./io"

const operations = {
  load: ["Loading lines…", "Couldn’t load these lines. Try again or download the original."],
  context: ["Loading context…", "Couldn’t load the surrounding lines. Try again."],
  search: ["Searching file…", "Couldn’t search this file. Try Find again."],
  filter: ["Filtering log…", "Couldn’t filter this log. Try Apply levels again."],
  copy: ["Preparing copy…", "Couldn’t copy. Download the original to save a copy."],
} satisfies Record<string, [string, string]>
type Kind = keyof typeof operations
export type Blocked = "stale" | "unavailable"
export function useOperations(lock: (reason: Blocked) => void) {
  const revoke = useFileRevoke()
  const active = useRef<AbortController | null>(null)
  const trigger = useRef<Element | null>(null)
  const [pending, setPending] = useState<Kind>()
  const [progress, setProgress] = useState({ value: 0, max: 0 })
  const [notice, setNotice] = useState({ message: "", download: false })

  useEffect(() => {
    function stop() {
      active.current?.abort()
      active.current = null
    }
    window.addEventListener("pagehide", stop)
    return () => {
      window.removeEventListener("pagehide", stop)
      stop()
    }
  }, [])

  const say = useCallback((message: string, download = false) => {
    setNotice({ message, download })
  }, [])
  function cancel(restore = false) {
    active.current?.abort()
    active.current = null
    setPending(undefined)
    say(restore ? "Canceled." : "")
    if (restore && trigger.current instanceof HTMLElement) trigger.current.focus()
  }

  // Commit only the latest operation, including after a slow JSON decode or
  // clipboard write that cannot itself be interrupted.
  async function run(kind: Kind, task: (action: Action) => Promise<() => void>, max = 0) {
    active.current?.abort()
    const controller = new AbortController()
    const { signal } = controller
    active.current = controller
    const element = document.activeElement
    trigger.current = element?.closest(".pick")?.querySelector("[data-popup-open]") ?? element
    setPending(kind)
    setProgress({ value: 0, max })
    say(operations[kind][0])
    try {
      const commit = await task({
        signal,
        progress(value, limit) {
          if (!signal.aborted) setProgress((current) => ({ value, max: limit ?? current.max }))
        },
      })
      if (!signal.aborted) commit()
    } catch (error) {
      if (signal.aborted) return
      const status = error instanceof RequestError ? error.status : 0
      if ([401, 403, 404, 409].includes(status)) {
        revoke(status)
        lock(status === 409 ? "stale" : "unavailable")
      } else if (status === 400)
        say("This source position is outside the file. Enter a valid line number.")
      else if (error instanceof CopyLimit)
        say("Copy is limited to 1 MiB. Download the original for the full file.", true)
      else say(operations[kind][1], kind === "load" || kind === "copy")
    } finally {
      if (active.current === controller) {
        active.current = null
        setPending(undefined)
      }
      controller.abort()
    }
  }

  return { pending, notice, progress, say, cancel, run }
}
