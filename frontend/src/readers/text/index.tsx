import { useCallback, useEffect, useEffectEvent, useLayoutEffect, useRef, useState } from "react"
import { Button } from "@/components/ui/button"
import {
  copyOriginal,
  readPage,
  runWorker,
  selectedBytes,
  sourceLink,
  sourcePosition,
  type CopyRange,
  type Position,
} from "./io"
import { filtered, found, type Found, type Page, type Row, type TextInfo } from "./schema"
import { useOperations, type Blocked } from "./operations"
import { Tools, type Jump } from "./tools"
import { allLevels, describe, matchOffset, Rows, showsHit, type Filter, type View } from "./view"

type Props = { file: TextInfo; focus: boolean }

export function TextReader(props: Props) {
  const current = new URL(location.href)
  const pin = current.searchParams.get("file_version")
  const initial = sourcePosition(current)
  return (
    <Snapshot
      key={JSON.stringify([props.file.pageUrl, pin, initial])}
      {...props}
      current={current}
      pin={pin}
      initial={initial}
    />
  )
}

type SnapshotProps = Props & { current: URL; pin: string | null; initial: Position }

function Snapshot({ file, focus, current, pin, initial }: SnapshotProps) {
  const version = file.pageUrl.split("/").at(-2)
  const [locked, lock] = useState<Blocked | undefined>(pin && pin !== version ? "stale" : undefined)
  const log = file.format === "log"
  return (
    <section
      id="file-line"
      className="text-file text-file--bare"
      aria-label={log ? "Log snapshot" : "Text file"}
      data-log-reader={log ? "" : undefined}
    >
      {locked !== undefined ? (
        <p className="text-file__notice" role="alert">
          {locked === "stale" ? (
            <>
              This file changed.{" "}
              <a href={sourceLink(current, focus)} ref={(link) => link?.focus()}>
                Reload artifact
              </a>{" "}
              to open the latest version.
            </>
          ) : (
            "This file is unavailable."
          )}
        </p>
      ) : (
        <>
          {log && (
            <p className="text-file__notice">
              Review logs for sensitive information before sharing.
            </p>
          )}
          {!file.lines ? (
            <p className="text-file__notice" role="status">
              {file.sizeBytes
                ? "This file contains only a UTF-8 byte order mark."
                : "This file is empty."}
            </p>
          ) : (
            <Reader
              file={file}
              initial={initial}
              lock={lock}
              link={(position) => sourceLink(current, focus, position, version)}
            />
          )}
        </>
      )}
    </section>
  )
}

type ReaderProps = {
  file: TextInfo
  initial: Position
  lock: (reason: Blocked) => void
  link: (position: Position) => string
}
function Reader({ file, initial, lock, link }: ReaderProps) {
  const log = file.format === "log"
  const { pending, notice, progress, say, cancel, run } = useOperations(lock)
  const [page, setPage] = useState<Page>()
  const [view, setView] = useState<View>({ position: initial })
  const [selected, select] = useState<Row>()
  const [levels, setLevels] = useState(allLevels)
  const [results, setResults] = useState<Filter>()
  const [matches, setMatches] = useState<Found>()
  const [ordinal, setOrdinal] = useState(0)
  const [wrap, setWrap] = useState(true)
  const [toolsKey, resetTools] = useState(0)
  const source = useRef<HTMLDivElement>(null)
  const target = useRef<number | undefined>(undefined)
  const { context } = view
  const selectLine = useCallback(
    (row: Row) => {
      select(row)
      if (!context) say("Line " + row.line + " selected.")
    },
    [context, say],
  )

  useLayoutEffect(() => {
    const region = source.current
    if (!region || target.current == null) return
    const mark = region.querySelector("mark")
    if (!log && mark) {
      mark.scrollIntoView?.({ block: "nearest" })
      target.current = undefined
      return
    }
    const button = log
      ? (region.querySelector<HTMLElement>('[data-line="' + target.current + '"] button') ??
        region.querySelector("button"))
      : null
    const element = button ?? region
    element.focus({ preventScroll: true })
    element.scrollIntoView?.({ block: button ? "nearest" : "start", inline: "nearest" })
    mark?.scrollIntoView?.({ block: "nearest" })
    target.current = undefined
  }, [page, log])

  function show(data: Page, next: View, line = 0, total = matches?.count ?? 0) {
    target.current = line
    setPage(data)
    setView(next)
    select(undefined)
    say(describe(data, next, total))
  }
  function navigate(next: View, line = 0, reset = false) {
    void run("load", async ({ signal }) => {
      const data =
        next.filter?.count === 0 ? { rows: [] } : await readPage(file, next.position, signal)
      return () => {
        if (reset) {
          setWrap(true)
          resetTools((key) => key + 1)
          setLevels(allLevels)
          setResults(undefined)
          setMatches(undefined)
          setOrdinal(0)
        }
        show(data, next, line)
      }
    })
  }
  const open = useEffectEvent(() => {
    void run("load", async ({ signal }) => {
      const data = await readPage(file, initial, signal)
      return () => {
        setPage(data)
        say("")
      }
    })
  })
  useEffect(() => {
    open()
  }, [])

  function clearFind() {
    cancel()
    setMatches(undefined)
    setOrdinal(0)
    setView((previous) => ({
      ...previous,
      match: undefined,
      context: previous.context && {
        ...previous.context,
        previous: { ...previous.context.previous, match: undefined },
      },
    }))
  }
  function find(query: string, caseSensitive: boolean, index: number, repeat = false) {
    void run(
      "search",
      async (action) => {
        const cached =
          !repeat &&
          matches &&
          [matches.first, matches.last, ...matches.matches].find((m) => m?.ordinal === index)
        const result =
          cached && matches
            ? matches
            : await runWorker(
                file,
                action,
                { operation: "find", levels, query, caseSensitive, ordinal: index },
                found,
              )
        const match = cached || result.matches.find((m) => m.ordinal === index)
        const position = match
          ? {
              offset: matchOffset(match),
              ...(log ? { from: match.line, through: match.line } : {}),
            }
          : {}
        const data = match && (await readPage(file, position, action.signal))
        return () => {
          setMatches(result)
          setOrdinal(match?.ordinal ?? 0)
          if (match && data) show(data, { position, match }, match.line, result.count)
          else
            say(
              levels === allLevels
                ? "No matches in the file."
                : "No matches at the selected levels.",
            )
        }
      },
      file.sizeBytes,
    )
  }

  function filter(mask: number, start = 0) {
    void run(
      "filter",
      async (action) => {
        const result = await runWorker(
          file,
          action,
          { operation: "filter", levels: mask, start },
          filtered,
        )
        const next = { position: { select: result.lines.join(",") }, filter: { ...result, start } }
        const data = result.lines.length
          ? await readPage(file, next.position, action.signal)
          : { rows: [] }
        return () => {
          if (mask !== levels) {
            setMatches(undefined)
            setOrdinal(0)
          }
          setResults(next.filter)
          setLevels(mask)
          show(data, next)
        }
      },
      file.lines,
    )
  }
  function surrounding() {
    const row = selected ?? page?.rows[0]
    if (!row && !context) return
    const hit =
      context?.hit ??
      (selected || !view.match
        ? { line: row?.line ?? 1, offset: row?.continued ? row.offset : undefined }
        : { line: view.match.line })
    const match = hit.line === view.match?.line ? view.match : undefined
    const from = Math.max(1, (context?.from ?? hit.line) - 5)
    const through = Math.min(file.lines, (context?.through ?? hit.line) + 5)
    void run("context", async ({ signal }) => {
      let position: Position = { line: from, from, through }
      let data = await readPage(file, position, signal)
      if (!showsHit(data, hit, match)) {
        const offset = match ? matchOffset(match) : hit.offset
        position = { ...(offset == null ? { line: hit.line } : { offset }), from, through }
        data = await readPage(file, position, signal)
      }
      return () =>
        show(
          data,
          { position, match, context: { hit, from, through, previous: context?.previous ?? view } },
          hit.line,
        )
    })
  }
  function copy(range?: CopyRange) {
    if (!range) return say("Select text in this file, then choose Copy selection.")
    if ("first" in range && range.last < range.first)
      return say("Enter the first line before or equal to the last.")
    void run("copy", async (action) => {
      await copyOriginal(file, action, range)
      return () => say("Copied to clipboard.")
    })
  }

  const jump: Jump = (position, event) => {
    if (event && (event.metaKey || event.shiftKey || event.ctrlKey || event.altKey)) return
    event?.preventDefault()
    navigate({ position })
  }
  function pageLink(position: Position | undefined, label: string) {
    if (!position) return null
    return (
      <a
        className="btn btn--quiet"
        href={link(position)}
        onClick={(event) => {
          if (event.metaKey || event.shiftKey || event.ctrlKey || event.altKey) return
          event.preventDefault()
          navigate(log ? { ...view, position } : { position })
        }}
      >
        {label}
      </a>
    )
  }
  const back =
    context?.previous ??
    (view.match && results
      ? { filter: results, position: { select: results.lines.join(",") } }
      : undefined)
  const group = view.filter

  return (
    <div
      className="text-file"
      data-no-wrap={wrap ? undefined : ""}
      data-log-reader={log ? "" : undefined}
    >
      <div className="file-head">
        <Tools
          key={toolsKey}
          file={file}
          wrap={wrap}
          setWrap={setWrap}
          filter={filter}
          find={find}
          clearFind={clearFind}
          ordinal={ordinal}
          total={matches?.count ?? 0}
          searching={pending === "search" || !!matches}
          link={link}
          jump={jump}
          copy={copy}
          selection={() => selectedBytes(source.current)}
          context={context ? undefined : surrounding}
          empty={!page?.rows.length}
          reset={() => navigate({ position: { line: 1 } }, 0, true)}
        />
        <div className="text-file__activity">
          <span role="status" aria-live="polite" data-file-status="">
            {notice.message}
          </span>
          {pending && progress.max > 0 && (
            <progress
              aria-label="File operation progress"
              value={progress.value}
              max={progress.max}
            />
          )}
          {pending && (
            <Button variant="quiet" onClick={() => cancel(true)}>
              Cancel
            </Button>
          )}
          {context && (
            <Button
              variant="quiet"
              disabled={context.from === 1 && context.through === file.lines}
              onClick={surrounding}
            >
              Expand context
            </Button>
          )}
          {back && (
            <Button
              variant="quiet"
              onClick={() => navigate(back, context?.hit.line ?? view.match?.line)}
            >
              Return to results
            </Button>
          )}
          {notice.download && (
            <a href={file.originalUrl} download>
              Download original
            </a>
          )}
          {!pending && !page && (
            <>
              <Button variant="quiet" onClick={() => navigate({ position: initial })}>
                Try again
              </Button>
              <Button variant="quiet" onClick={() => jump({ line: 1 })}>
                First page
              </Button>
            </>
          )}
        </div>
      </div>
      {page && (
        <>
          {page.starts_inside_line && (
            <p className="text-file__notice">This page starts within a line.</p>
          )}
          <div
            ref={source}
            className="text-file__source"
            role="region"
            aria-label="File contents"
            tabIndex={0}
            aria-busy={!!pending}
          >
            <Rows log={log} page={page} view={view} selected={selected} select={selectLine} />
          </div>
          {group ? (
            <nav className="text-file__pager text-file__filter-pager" aria-label="Filtered lines">
              <Button
                variant="quiet"
                disabled={!group.start}
                onClick={() => filter(levels, Math.max(0, group.start - 12))}
              >
                Previous results
              </Button>
              <Button
                variant="quiet"
                disabled={group.start + group.lines.length >= group.count}
                onClick={() => filter(levels, group.start + group.lines.length)}
              >
                Next results
              </Button>
            </nav>
          ) : (
            <nav className="text-file__pager" aria-label="Source pages">
              {page.continues && <span>Line continues on the next page.</span>}
              {pageLink(page.previous, "Previous page")}
              {pageLink(page.next, "Next page")}
            </nav>
          )}
        </>
      )}
    </div>
  )
}
