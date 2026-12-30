import { lazy, Suspense, useId, useLayoutEffect, useRef, type ReactNode } from "react"
import { RequestError, useData, type Session } from "@/api/client"
import { Format, formatLabel, Icon } from "@/components/icons"
import { Button } from "@/components/ui/button"
import type { JSONInfo } from "../json/schema"
import { useFileRevoke } from "../access"
import { sourceSchema, type SourcePage } from "./schema"
import { confirmFile, CopyFile, maxCopyBytes } from "./copy-file"
import { plainClick } from "../../../../internal/ui/static/js/viewer.js"

export { CopyFile }
const JSONPage = lazy(async () => ({ default: (await import("../json/source")).JSONSource }))

type Props = {
  session: Session
  id: string
  title: string
  format: string
  downloadUrl: string
  query: string
  onClose: () => void
  onPage: (query: string) => void
  json?: JSONInfo
  formulaCells?: number
  sizeBytes?: number
}

export function SourceViewer(props: Props) {
  if (["txt", "log", "image"].includes(props.format)) return null
  return <SourceDialog {...props} />
}

function SourceDialog({
  session,
  id,
  title,
  format,
  downloadUrl,
  query,
  onClose,
  onPage,
  json,
  formulaCells,
  sizeBytes,
}: Props) {
  const dialog = useRef<HTMLDialogElement>(null)
  const content = useRef<HTMLDivElement>(null)
  const titleId = useId()
  const path =
    "/_/api/v1/artifacts/" + encodeURIComponent(id) + "/source" + (query ? "?" + query : "")
  const { data, error, refetch } = useData(session, path, sourceSchema, "read")
  const status = error instanceof RequestError ? error.status : data ? 200 : 0
  const stored = format === "csv" || format === "json"
  const revoke = useFileRevoke()
  useLayoutEffect(() => {
    if (error instanceof RequestError) revoke(error.status)
  }, [error, revoke])

  useLayoutEffect(() => {
    const box = dialog.current
    if (!box) return
    const active = document.activeElement
    const opener = active?.closest(".pick")?.querySelector("button[aria-expanded]") ?? active
    box.showModal()
    return () => {
      box.close()
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus({ preventScroll: true })
    }
  }, [])

  useLayoutEffect(() => {
    const box = dialog.current
    if (!box) return
    box.scrollTop = 0
    if (content.current) content.current.scrollTop = 0
    box.focus({ preventScroll: true })
  }, [path])

  const original = data ? (
    <PagedLines page={data} format={format} onPage={onPage} />
  ) : error ? (
    <SourceError status={status} onPage={onPage} retry={refetch} />
  ) : (
    <Pending />
  )

  function viewer({ actions, body }: { actions: ReactNode; body: ReactNode }) {
    return (
      <section className="viewer source">
        <header className="viewer__bar">
          <div className="source__head">
            <Format format={format} />
            <div className="source__names">
              <h2 id={titleId} className="source__title" title={title}>
                <span className="visually-hidden">Source of</span> <bdi>{title}</bdi>
              </h2>
              <p className="source__facts" role="status">
                Source{data?.facts && " · " + data.facts}
              </p>
            </div>
          </div>
          <div className="viewer__actions">
            {actions}
            <a
              className="btn btn--quiet"
              download
              href={downloadUrl}
              title="Download the original file"
              onClick={(event) => {
                if (!confirmFile(formulaCells)) event.preventDefault()
              }}
            >
              <Icon name="download" small />
              <span className="source__label">Download</span>
            </a>
            <Button
              variant="icon"
              aria-label="Close source"
              title="Back to the artifact (Escape)"
              aria-keyshortcuts="Escape"
              onClick={onClose}
            >
              <Icon name="x" />
            </Button>
          </div>
        </header>
        <div className="source__body" ref={content}>
          {body}
        </div>
      </section>
    )
  }

  return (
    <dialog
      ref={dialog}
      className="viewer-dialog"
      aria-labelledby={titleId}
      tabIndex={-1}
      onCancel={(event) => {
        if (event.target !== event.currentTarget) return
        event.preventDefault()
        onClose()
      }}
      onClick={(event) => {
        if (event.target === event.currentTarget) onClose()
      }}
    >
      <div className="viewer-dialog__slot">
        {json && data ? (
          <Suspense fallback={viewer({ actions: null, body: <Pending /> })}>
            <JSONPage file={json} original={original}>
              {viewer}
            </JSONPage>
          </Suspense>
        ) : (
          viewer({
            actions: data && (!stored || sizeBytes === undefined || sizeBytes <= maxCopyBytes) && (
              <CopyFile
                toolbar
                stored={stored}
                downloadUrl={downloadUrl}
                formulaCells={formulaCells}
              />
            ),
            body: original,
          })
        )}
      </div>
    </dialog>
  )
}

function Pending() {
  return (
    <div role="status" className="p-3">
      <span className="visually-hidden">Loading source…</span>
      <div className="skeleton-box p-3" aria-hidden="true" />
    </div>
  )
}

function SourceError({
  status,
  onPage,
  retry,
}: {
  status: number
  onPage: Props["onPage"]
  retry: () => void
}) {
  return (
    <div className="text-file__notice" role="alert">
      {status === 409 ? (
        <>
          This file changed. <a href={sourceHref("")}>Reload artifact</a>
        </>
      ) : status === 400 ? (
        <>
          This position is outside the file.
          <Button variant="quiet" onClick={() => onPage("")}>
            First page
          </Button>
        </>
      ) : [401, 403, 404].includes(status) ? (
        "This file is unavailable."
      ) : (
        <>
          Couldn’t load the source.{" "}
          <Button variant="quiet" onClick={retry}>
            Try again
          </Button>
        </>
      )}
    </div>
  )
}

// Keep the reader's return address for new tabs and a fresh load after a version change.
function sourceHref(query: string) {
  const params = new URLSearchParams(query)
  const current = new URLSearchParams(location.search)
  params.set("view", "source")
  for (const name of ["from", "focus"]) {
    const value = current.get(name)
    if (value) params.set(name, value)
  }
  return "?" + params.toString()
}

function PagedLines({
  page,
  format,
  onPage,
}: {
  page: SourcePage
  format: string
  onPage: Props["onPage"]
}) {
  function step(query: string, label: string) {
    if (!query) return null
    return (
      <a
        className="btn btn--quiet"
        href={sourceHref(query)}
        onClick={(event) => {
          if (!plainClick(event)) return
          event.preventDefault()
          onPage(query)
        }}
      >
        {label}
      </a>
    )
  }
  return (
    <>
      {page.startsInsideLine && (
        <p className="text-file__notice">This page starts within a line.</p>
      )}
      <pre
        className="text-file__source source-text"
        role="region"
        tabIndex={0}
        aria-label={formatLabel(format) + " source"}
      >
        <code className="text-file__rows chroma">
          {page.lines.map((line) => (
            <span key={line.number} className="text-file__row">
              <span className="text-file__number" data-n={line.number} aria-hidden="true" />
              {/* Only Go's escaped source with syntax spans reaches this boundary. */}
              <span
                className="text-file__text"
                dangerouslySetInnerHTML={{ __html: line.html + "\n" }}
              />
            </span>
          ))}
        </code>
      </pre>
      {(page.previous || page.next) && (
        <nav className="text-file__pager" aria-label="Source pages">
          {step(page.previous, "Previous page")}
          {page.continues && <span>Line continues on the next page.</span>}
          {step(page.next, "Next page")}
        </nav>
      )}
    </>
  )
}
