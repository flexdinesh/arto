import { Fragment, useEffect, useLayoutEffect, useState, type ReactNode } from "react"
import { Link } from "@tanstack/react-router"
import type { z } from "zod"
import { keepPreviousData } from "@tanstack/react-query"
import { dataQuery, RequestError, useRead, useSession, type Session } from "@/api/client"
import { useDelayedPending } from "@/components/pending"
import { Load } from "@/components/common"
import { Format, Icon, formatLabel } from "@/components/icons"
import { Navigation } from "@/components/shell"
import { useShellPlace } from "@/components/place"
import { ArtifactSkeleton } from "@/components/skeletons"
import { SearchButton } from "@/components/search"
import { Button } from "@/components/ui/button"
import { FileAccess } from "@/readers/access"
import { originFilters } from "@/urls"
import { copyText } from "../../../internal/ui/static/js/clipboard.js"
import { historyEndpoint, type HistorySearch } from "./search"
import { revision, diff, type Revision, type Diff } from "./schema"
import { FileView } from "./file"
import { Changes, Fields } from "./changes"

type Props = { id: string; version: string; search: HistorySearch }

export function RevisionPage(props: Props) {
  return (
    <Load query={useSession()} fallback={<ArtifactSkeleton />}>
      {(session) => <Snapshot {...props} session={session} />}
    </Load>
  )
}
export function DiffPage(props: Props) {
  return (
    <Load query={useSession()} fallback={<ArtifactSkeleton />}>
      {(session) => <Comparison {...props} session={session} />}
    </Load>
  )
}

// Paging a file keeps the current page until its skeleton is due.
function usePage<T>(session: Session, path: string, schema: z.ZodType<T>) {
  const query = useRead({
    ...dataQuery(session, path, schema, "read"),
    placeholderData: keepPreviousData,
  })
  const waiting = useDelayedPending(query.isPlaceholderData)
  return waiting ? { ...query, data: undefined } : query
}

function Snapshot({ session, id, version, search }: Props & { session: Session }) {
  const query = usePage(session, historyEndpoint(id, version, false, search), revision)
  if (query.error instanceof RequestError && query.error.status === 400) {
    return (
      <main id="main" className="empty empty--error" role="alert">
        <h1 className="empty__title">This position is outside the file.</h1>
        <Link
          className="btn"
          to="/p/$id/revisions/$version"
          params={{ id, version }}
          search={{ from: search.from, group: search.group, type: search.type }}
        >
          First page
        </Link>
      </main>
    )
  }
  return (
    <Load query={query} fallback={<ArtifactSkeleton />}>
      {(data) => (
        <Layout data={data} search={search} side={<Details data={data} />}>
          <Heading>
            {data.file || data.format === "mermaid" ? formatLabel(data.format) : "Markdown"} at v
            {data.version}
          </Heading>
          {data.file ? (
            <FileView file={data.file} format={data.format} search={search} side="" />
          ) : (
            <Source text={data.body} label={data.format === "mermaid" ? "Mermaid" : "Markdown"} />
          )}
          {data.htmlSource && (
            <>
              <Heading>HTML at v{data.version}</Heading>
              <Source text={data.htmlSource} label="HTML" />
            </>
          )}
        </Layout>
      )}
    </Load>
  )
}

function Comparison({ session, id, version, search }: Props & { session: Session }) {
  const query = usePage(session, historyEndpoint(id, version, true, search), diff)
  return (
    <Load query={query} fallback={<ArtifactSkeleton />}>
      {(data) => (
        <Layout data={data} search={search} side={<Fields fields={data.fields} />}>
          <Changes data={data} search={search} />
        </Layout>
      )}
    </Load>
  )
}

function Heading({ children }: { children: ReactNode }) {
  return (
    <div className="section__head">
      <h2 className="section__title">{children}</h2>
    </div>
  )
}

function Layout({
  data: d,
  search,
  children,
  side,
}: {
  data: Revision | Diff
  search: HistorySearch
  children: ReactNode
  side: ReactNode
}) {
  const changes = "fields" in d
  const title = changes ? "Changes in v" + d.version : "Revision " + d.version + " of " + d.total
  const revisionPath = "/p/" + d.id + "/revisions/" + d.version
  const from = { from: search.from, group: search.group, type: search.type }
  useShellPlace({ home: d.home })
  useLayoutEffect(() => {
    const target = document.getElementById(location.hash.slice(1))
    if (target) target.scrollIntoView()
    else window.scrollTo(0, 0)
  }, [revisionPath, changes, search])
  return (
    <>
      <title>{title + " · " + d.title + " · Arto"}</title>
      <FileAccess key={revisionPath}>
        <main id="main" className="shell-page revision-page">
          <header className="page-head">
            <Navigation />
            <div className="page-head__text">
              <h1 className="page-head__title">{title}</h1>
            </div>
            <div className="page-head__actions">
              <SearchButton />
              {changes ? (
                <Link className="btn" to={revisionPath} search={from}>
                  View v{d.version}
                </Link>
              ) : (
                d.version > 1 && (
                  <Link className="btn" to={revisionPath + "/diff"} search={from}>
                    Compare with v{d.version - 1}
                  </Link>
                )
              )}
              <Link
                className="btn btn--quiet"
                to={d.path}
                search={{ ...from, panel: "revisions" }}
                aria-label="Current version"
              >
                <Icon name="arrow-left" />
                <span className="file-tools__label">Current version</span>
              </Link>
            </div>
          </header>
          <div className="page-intro">
            <nav className="crumbs" aria-label="Breadcrumb">
              <ol>
                <li>
                  <Link to={d.home} search={originFilters(from)}>
                    Artifacts
                  </Link>
                </li>
                <li>
                  <Link to={d.path} search={from}>
                    {d.title}
                  </Link>
                </li>
                {changes && (
                  <li>
                    <Link to={revisionPath} search={from}>
                      v{d.version}
                    </Link>
                  </li>
                )}
                <li>
                  <span aria-current="page">{changes ? "Changes" : "v" + d.version}</span>
                </li>
              </ol>
            </nav>
            <p className="comment-line">
              <span className="revision-meta">
                {changes
                  ? d.version > 1 && <span>Compared with v{d.version - 1}</span>
                  : d.snapshot
                      .filter((f) => f.label === "Status" || f.label === "Visibility")
                      .map((f) => (
                        <span className="status status--plain" key={f.label}>
                          {f.value}
                        </span>
                      ))}
                <Saved value={d.saved} />
                {d.note && <span>{d.note}</span>}
                {d.via && <span>via {d.via}</span>}
                {d.version === 1 && !changes && <span>First version</span>}
              </span>
            </p>
          </div>
          {changes && d.version === 1 ? (
            <div className="empty empty--compact panel">
              <h2 className="empty__title">v1 is the first version</h2>
              <p>There’s no earlier version to compare.</p>
            </div>
          ) : (
            <div className="detail-grid">
              <section aria-label={title}>
                {children}
                {(d.newer || d.older) && (
                  <nav className="pager" aria-label="Pagination">
                    <p className="pager__status">{changes ? title + " of " + d.total : title}</p>
                    <div className="flex gap-2">
                      {d.newer ? (
                        <Link className="btn" rel="prev" to={d.newer} search={from}>
                          <Icon name="arrow-left" />
                          Previous
                        </Link>
                      ) : (
                        <Button disabled>Previous</Button>
                      )}
                      {d.older ? (
                        <Link className="btn" rel="next" to={d.older} search={from}>
                          Next
                          <Icon name="arrow-right" />
                        </Link>
                      ) : (
                        <Button disabled>Next</Button>
                      )}
                    </div>
                  </nav>
                )}
              </section>
              <div className="detail-side">{side}</div>
            </div>
          )}
        </main>
      </FileAccess>
    </>
  )
}

function Saved({ value }: { value: string }) {
  return (
    <time dateTime={value}>
      {new Date(value).toLocaleString("en", { dateStyle: "medium", timeStyle: "short" })}
    </time>
  )
}

function Details({ data: d }: { data: Revision }) {
  return (
    <section>
      <Heading>Snapshot</Heading>
      <dl className="meta-list">
        {d.snapshot.map((f) => (
          <Fragment key={f.label}>
            <dt>{f.label}</dt>
            <dd>
              {f.label === "Format" && <Format format={d.format} />}
              {f.value}
            </dd>
          </Fragment>
        ))}
        <dt>Saved</dt>
        <dd>
          <Saved value={d.saved} />
        </dd>
        <dt>Note</dt>
        <dd>{d.note || "No note"}</dd>
        {d.via && (
          <>
            <dt>Via</dt>
            <dd>{d.via}</dd>
          </>
        )}
        <dt>Persona</dt>
        <dd>
          {d.persona} <span className="muted">(current)</span>
        </dd>
      </dl>
    </section>
  )
}

function Source({ text, label }: { text: string; label: string }) {
  const [feedback, setFeedback] = useState("")
  useEffect(() => {
    if (!feedback) return
    const timer = setTimeout(() => setFeedback(""), 1800)
    return () => clearTimeout(timer)
  }, [feedback])
  const lines = text.replace(/\r\n?/g, "\n").replace(/\n$/, "").split("\n")
  async function copy() {
    try {
      await copyText(text)
      setFeedback("Copied")
    } catch {
      setFeedback("Copy failed")
    }
  }
  return (
    <div className="panel revision-source">
      <div className="panel__head">
        <span className="panel__meta">
          {lines.length} {lines.length === 1 ? "line" : "lines"}
        </span>
        <Button variant="quiet" className="btn--sm" onClick={copy} aria-live="polite">
          <Icon name="copy" small />
          {feedback || "Copy"}
        </Button>
      </div>
      <pre
        className="text-file__source source-text"
        tabIndex={0}
        role="region"
        aria-label={label + " source"}
      >
        <code className="text-file__rows chroma">
          {lines.map((line, i) => (
            <span className="text-file__row" key={i}>
              <span className="text-file__number" data-n={i + 1} aria-hidden="true" />
              <span className="text-file__text">{line + "\n"}</span>
            </span>
          ))}
        </code>
      </pre>
    </div>
  )
}
