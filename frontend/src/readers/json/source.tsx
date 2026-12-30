import { FileAccess } from "../access"
import { useLayoutEffect, useRef, useState, type ReactNode } from "react"
import { Button } from "@/components/ui/button"
import { Popover, PopoverTrigger, PopoverContent, PopoverClose } from "@/components/ui/popover"
import { Icon } from "@/components/icons"
import { representation, type JSONInfo, type ViewCursor } from "./schema"
import { visible } from "../../../../internal/ui/static/js/json-tree.js"
import { useWorker, type Mode } from "./worker"

type SourceProps = {
  file: JSONInfo
  original: ReactNode
  children: (slots: { actions: ReactNode; body: ReactNode }) => ReactNode
}

export function JSONSource(props: SourceProps) {
  return (
    <FileAccess key={props.file.originalUrl}>
      <Source {...props} />
    </FileAccess>
  )
}

const labels = { original: "Original", formatted: "Formatted", minified: "Minified" }
type View = keyof typeof labels
const views: View[] = ["original", "formatted", "minified"]
type Page = { cursor: ViewCursor; next: ViewCursor; history: ViewCursor[]; text: string }

function Source({ file, original, children }: SourceProps) {
  const [mode, setMode] = useState<View>("original")
  const [page, setPage] = useState<Page>()
  const { activity, busy, stop, run, copy } = useWorker(file)

  const output = useRef<HTMLPreElement>(null)
  useLayoutEffect(() => {
    if (!page) return
    output.current?.focus({ preventScroll: true })
    output.current?.scrollIntoView?.({ block: "start" })
  }, [page])

  function show(view: Mode, cursor?: ViewCursor, history: ViewCursor[] = []) {
    run(
      view === "formatted" ? "Formatting JSON…" : "Minifying JSON…",
      { type: "view", mode: view, cursor },
      representation,
      (result) => {
        setPage({ text: visible(result.text), next: result.next, cursor, history })
        return !result.next
          ? "End of JSON."
          : result.withinToken
            ? "This token continues on the next page."
            : "JSON continues on the next page."
      },
    )
  }
  function select(view: View) {
    stop()
    setPage(undefined)
    setMode(view)
    if (view !== "original") show(view)
  }
  const actions = (
    <>
      <div className="pick pick--end json-views">
        <Popover>
          <PopoverTrigger className="btn btn--quiet pick__toggle">
            <span className="visually-hidden">JSON text: </span>
            {labels[mode]}
            <Icon name="chevron-down" small className="pick__chevron" />
          </PopoverTrigger>
          <PopoverContent aria-label="JSON text">
            {views.map((view) => (
              <PopoverClose
                key={view}
                className="pick__option"
                aria-current={view === mode || undefined}
                onClick={() => select(view)}
              >
                <span className="pick__label">{labels[view]}</span>
                <Icon name="check" small className="pick__check" />
              </PopoverClose>
            ))}
          </PopoverContent>
        </Popover>
      </div>
      <Button
        variant="quiet"
        title="Copy this view"
        disabled={busy}
        onClick={() =>
          mode === "original"
            ? copy({ type: "value", start: 0, end: file.sizeBytes }, "Original copied.")
            : copy({ type: "view", mode, all: true }, "JSON copied.")
        }
      >
        <Icon name="copy" small />
        <span className="source__label">Copy</span>
      </Button>
    </>
  )
  const body = (
    <>
      {activity}
      {mode === "original" ? (
        original
      ) : (
        <div aria-busy={busy}>
          <pre
            ref={output}
            className="json-file__transform"
            tabIndex={0}
            aria-label="JSON representation"
          >
            {page?.text}
          </pre>
          {page && (
            <nav className="text-file__form json-file__views" aria-label="Representation pages">
              {page.cursor && (
                <Button variant="quiet" disabled={busy} onClick={() => show(mode)}>
                  First page
                </Button>
              )}
              <Button
                variant="quiet"
                disabled={busy || !page.history.length}
                onClick={() => show(mode, page.history.at(-1), page.history.slice(0, -1))}
              >
                Previous page
              </Button>
              <Button
                variant="quiet"
                disabled={busy || !page.next}
                onClick={() => show(mode, page.next, [...page.history, page.cursor].slice(-32))}
              >
                Next page
              </Button>
            </nav>
          )}
        </div>
      )}
    </>
  )
  return children({ actions, body })
}
