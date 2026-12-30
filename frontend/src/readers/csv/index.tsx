import { useCallback, useLayoutEffect, useRef, useState } from "react"
import { Button } from "@/components/ui/button"
import { position } from "@/urls"
import { useFileRevoke } from "../access"
import { Grid } from "./grid"
import { Toolbar } from "./toolbar"
import { SheetWorker, type Criteria, type Progress } from "./worker"
import type { CSVInfo, Page } from "./schema"

type Props = {
  file: CSVInfo
  focus: boolean
  openSource: (offset?: number) => void
}
type View = { criteria: Criteria; page: Page; revision: number }
type Operation = (signal: AbortSignal) => Promise<string | void>
export type Run = (operation: Operation) => void
const progressLabels = {
  load: "Reading CSV…",
  filter: "Filtering rows…",
  sort: "Sorting rows…",
  copy: "Preparing copy…",
}
function reloadHref() {
  const url = new URL(location.href)
  for (const key of Object.keys(position.shape)) url.searchParams.delete(key)
  return url.pathname + url.search + url.hash
}

export function CSVReader(props: Props) {
  return <Sheet key={props.file.originalUrl} {...props} />
}

function Sheet({ file, openSource }: Props) {
  const [progress, setProgress] = useState<Progress>()
  const [client] = useState(() => new SheetWorker(file, setProgress))
  const revoke = useFileRevoke()
  const [view, setView] = useState<View | undefined>(() => ({
    criteria: { hasHeader: file.hasHeader, find: "", filters: [], sort: null },
    page: file.sheet,
    revision: 0,
  }))
  const [message, setMessage] = useState("")
  const [blocked, setBlocked] = useState<"stale" | "unavailable">()
  const [retry, setRetry] = useState<Operation>()
  const [busy, setBusy] = useState(false)
  const active = useRef<AbortController | null>(null)
  const notice = useRef<HTMLDivElement>(null)

  const stop = useCallback(() => {
    active.current?.abort()
    active.current = null
    client.dispose()
  }, [client])

  const run: Run = useCallback(
    async (operation: Operation) => {
      if (active.current) return
      const controller = new AbortController()
      active.current = controller
      setBusy(true)
      setRetry(undefined)
      setMessage("Reading sheet…")
      const { signal } = controller
      try {
        const status = await operation(signal)
        if (!signal.aborted) setMessage(status || "")
      } catch (error) {
        if (signal.aborted) return
        const reason = error instanceof Error ? error.message : ""
        if (reason === "stale" || reason === "unavailable") {
          client.dispose()
          setView(undefined)
          setBlocked(reason)
          revoke(reason === "stale" ? 409 : 404)
          setMessage(
            reason === "stale"
              ? "This file changed. Reload the artifact to read its current version."
              : "This file is no longer available.",
          )
        } else if (reason === "copy-limit") {
          setMessage(
            "This selection exceeds the 1 MiB clipboard limit. Select fewer cells or download the original.",
          )
        } else if (reason === "query") {
          setMessage("The sheet could not apply these controls. Check the column and query.")
        } else {
          client.dispose()
          setMessage("The sheet operation failed. Retry or open Source.")
          setRetry(() => operation)
        }
      } finally {
        if (!signal.aborted) {
          active.current = null
          setBusy(false)
          setProgress(undefined)
        }
      }
    },
    [client, revoke],
  )

  const setPage = useCallback(
    (page: Page) => setView((current) => current && { ...current, page }),
    [],
  )

  useLayoutEffect(() => {
    function restore(event: PageTransitionEvent) {
      if (event.persisted) location.reload()
    }
    function hide() {
      stop()
      setView(undefined)
      setRetry(undefined)
    }
    window.addEventListener("pagehide", hide)
    window.addEventListener("pageshow", restore)
    return () => {
      stop()
      window.removeEventListener("pagehide", hide)
      window.removeEventListener("pageshow", restore)
    }
  }, [stop])

  useLayoutEffect(() => {
    if (blocked) notice.current?.focus()
  }, [blocked])

  function cancel() {
    stop()
    setBusy(false)
    setProgress(undefined)
    setMessage("Operation cancelled.")
  }

  return (
    <section className="text-file text-file--bare" aria-label="CSV file">
      <div className="file-head">
        {view && (
          <Toolbar
            {...view}
            busy={busy}
            apply={(criteria) =>
              run(async (signal) => {
                const page = await client.view(signal, criteria, {
                  rowStart: 0,
                  columnStart: view.page.columnStart,
                })
                if (!signal.aborted) setView({ criteria, page, revision: view.revision + 1 })
              })
            }
          />
        )}
        <div ref={notice} tabIndex={-1} className="text-file__activity csv-file__activity">
          <span data-csv-status="" role="status">
            {progress ? progressLabels[progress.phase] : message}
          </span>
          {progress && (
            <progress
              aria-label="Sheet operation progress"
              max={progress.total || undefined}
              value={progress.total ? progress.loaded : undefined}
            />
          )}
          {busy && (
            <Button variant="quiet" onClick={cancel}>
              Cancel
            </Button>
          )}
          {retry && (
            <>
              <Button variant="quiet" onClick={() => run(retry)}>
                Retry
              </Button>
              <Button variant="quiet" onClick={() => openSource()}>
                Open Source
              </Button>
            </>
          )}
          {blocked === "stale" && <a href={reloadHref()}>Reload artifact</a>}
        </div>
      </div>
      {view && (
        <>
          {file.raggedRecords > 0 && (
            <p className="text-file__notice">
              {file.raggedRecords.toLocaleString()}{" "}
              {file.raggedRecords === 1 ? "record has" : "records have"} an uneven number of cells.
              Missing cells are marked.
            </p>
          )}
          {file.formulaCells > 0 && (
            <p className="text-file__notice">
              {file.formulaCells.toLocaleString()}{" "}
              {file.formulaCells === 1 ? "cell looks" : "cells look"} like a formula. Spreadsheet
              apps may evaluate them.
            </p>
          )}
          <Grid
            key={view.revision}
            {...view}
            client={client}
            run={run}
            busy={busy}
            setPage={setPage}
          />
        </>
      )}
    </section>
  )
}
