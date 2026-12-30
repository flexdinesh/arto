import { lazy, Suspense } from "react"
import { Link, useNavigate } from "@tanstack/react-router"
import { Icon } from "@/components/icons"
import { Button } from "@/components/ui/button"
import { confirmFile } from "@/readers/source/copy-file"
import { parseSearch } from "@/urls"
import { changePage, type HistorySearch, type Side } from "./search"
import type { HistoryFile } from "./schema"

const ImageReader = lazy(async () => ({ default: (await import("@/readers/image")).ImageReader }))
const JSONReader = lazy(async () => ({ default: (await import("@/readers/json")).JSONReader }))
const CSVReader = lazy(async () => ({ default: (await import("@/readers/csv")).CSVReader }))
const TextReader = lazy(async () => ({ default: (await import("@/readers/text")).TextReader }))

type Props = { file: HistoryFile; format: string; search: HistorySearch; side: Side }
export function PageLink({
  url,
  search,
  children,
}: {
  url: string
  search: HistorySearch
  children: string
}) {
  if (!url) return null
  const target = new URL(url, location.href)
  return (
    <Link
      className="btn btn--quiet"
      to={target.pathname}
      search={{
        ...parseSearch(target.search),
        from: search.from,
        group: search.group,
        type: search.type,
      }}
      hash={target.hash.slice(1)}
    >
      {children}
    </Link>
  )
}

function Download({ file }: { file: HistoryFile }) {
  const download = (
    <a
      className="btn btn--quiet"
      href={file.downloadUrl}
      download
      onClick={(event) => {
        if (!confirmFile(file.formulaCells)) event.preventDefault()
      }}
    >
      <Icon name="download" small />
      {file.image ? "Download image" : "Download original"}
    </a>
  )
  if (file.image)
    return (
      <details className="text-file__disclosure image-file__download">
        <summary>Download original</summary>
        <p className="text-file__notice">
          The original may contain embedded location or device information.
        </p>
        {download}
      </details>
    )
  return (
    <>
      {download}
      {file.formulaCells > 0 && (
        <p className="text-file__notice">
          Spreadsheet apps may evaluate formula-like cells in this CSV.
        </p>
      )}
    </>
  )
}

export function FileView(props: Props) {
  const { file: f, side, format, search } = props
  const { image, reader, cell } = f
  const name = side === "before_" ? "Before" : "After"
  const anchor = "file-" + side + "line"
  const navigate = useNavigate()
  const openSource = (offset = 0) =>
    void navigate({
      to: ".",
      search: changePage(search, side, {
        [format + "_view"]: format === "json" ? "original" : "source",
        offset: String(offset),
      }),
      hash: anchor,
    })
  return (
    <section
      aria-label={(side ? name : "File") + " · v" + f.version}
      id={reader?.format === "txt" || reader?.format === "log" ? undefined : anchor}
    >
      {side && (
        <div className="section__head">
          <h3 className="section__title">
            {name} · v{f.version}
          </h3>
        </div>
      )}
      {image && side && (
        <div className="image-file__comparison">
          <img
            src={image.path + "/preview"}
            alt={image.alt || f.name}
            width={image.width}
            height={image.height}
            decoding="async"
          />
        </div>
      )}
      <dl className="meta-list">
        <dt>File</dt>
        <dd className="text-file__digest">
          <bdi>{f.name}</bdi>
        </dd>
        <dt>Size</dt>
        <dd>
          {f.sizeBytes.toLocaleString()} bytes
          {format === "json"
            ? " · " + f.root + " · Depth " + f.depth
            : format === "csv"
              ? " · " + f.records + " records"
              : !image
                ? " · " + f.lines + " lines"
                : ""}
        </dd>
        {image && (
          <>
            <dt>Dimensions</dt>
            <dd>
              {image.width} × {image.height} px
            </dd>
            <dt>Media type</dt>
            <dd className="mono">{f.mime}</dd>
            {f.frames > 0 && (
              <>
                <dt>Frames</dt>
                <dd>{f.frames}</dd>
              </>
            )}
            <dt>Motion</dt>
            <dd>{image.animated ? "Animated" : "Static"}</dd>
            {side && (
              <>
                <dt>Alt text</dt>
                <dd>{image.alt || "None"}</dd>
              </>
            )}
          </>
        )}
        <dt>SHA-256</dt>
        <dd className="mono text-file__digest">{f.sha256}</dd>
      </dl>
      <Download file={f} />
      <Suspense fallback={<p role="status">Loading file…</p>}>
        {image && !side && <ImageReader image={image} focus={false} />}
        {reader?.format === "json" && (
          <JSONReader file={reader} focus={false} openSource={openSource} />
        )}
        {reader?.format === "csv" && (
          <CSVReader file={reader} focus={false} openSource={openSource} />
        )}
        {(reader?.format === "txt" || reader?.format === "log") && (
          <TextReader file={reader} focus={false} />
        )}
      </Suspense>
      {cell && (
        <section className="panel" id={anchor + "-cell"}>
          <h3 className="section__title">
            Record {cell.record}, column {cell.column}
          </h3>
          {cell.continued && <p>Continued from the previous page.</p>}
          <pre className="text-file__source">{cell.missing ? "Missing field" : cell.text}</pre>
          <PageLink url={cell.next} search={search}>
            Continue cell
          </PageLink>
        </section>
      )}
      {f.page && <FilePage {...props} page={f.page} />}
    </section>
  )
}

function FilePage({
  file,
  format,
  search,
  side,
  page,
}: Props & { page: NonNullable<HistoryFile["page"]> }) {
  const navigate = useNavigate()
  const hash = "file-" + side + "line"
  function go(changes: Record<string, string>) {
    void navigate({ to: ".", search: changePage(search, side, changes), hash })
  }
  if (page.message)
    return (
      <p role="alert" className="text-file__notice">
        {page.message}{" "}
        <PageLink url={page.reload} search={search}>
          First page
        </PageLink>
      </p>
    )
  return (
    <div className="panel text-file">
      <div className="panel__head">
        {(format === "csv" || format === "json") && (
          <Button
            variant="quiet"
            onClick={() => go(format === "csv" ? { csv_view: "sheet" } : { json_view: "tree" })}
          >
            {format === "csv" ? "Sheet" : "Tree"}
          </Button>
        )}
        {file.lines > 0 && (
          <form
            className="file-panel__row"
            onSubmit={(event) => {
              event.preventDefault()
              const line = String(new FormData(event.currentTarget).get("line"))
              const changes: Record<string, string> = { line }
              if (format === "json") changes.json_view = "original"
              if (format === "csv") changes.csv_view = "source"
              go(changes)
            }}
          >
            <label>
              Line{" "}
              <input
                className="input text-file__line-field"
                type="number"
                name="line"
                min="1"
                max={file.lines}
                required
              />
            </label>
            <Button type="submit" variant="quiet">
              Go
            </Button>
          </form>
        )}
      </div>
      {page.startsInsideLine && (
        <p className="text-file__notice">This page starts within a line.</p>
      )}
      {!page.rows.length ? (
        <p className="text-file__notice">This file is empty.</p>
      ) : (
        <div className="text-file__source" tabIndex={0} role="region" aria-label="File contents">
          <div className="text-file__rows" role="list">
            {page.rows.map((row) => (
              <div
                className="text-file__row"
                role="listitem"
                key={row.offset}
                data-continued={row.continued ? "" : undefined}
              >
                <span className="text-file__number">{row.line}</span>
                <bdi className="text-file__text">{row.text}</bdi>
              </div>
            ))}
          </div>
        </div>
      )}
      <nav className="text-file__pager" aria-label="Source pages">
        {page.continues && <span>Line continues on the next page.</span>}
        <PageLink url={page.previous} search={search}>
          Previous page
        </PageLink>
        <PageLink url={page.next} search={search}>
          Next page
        </PageLink>
      </nav>
    </div>
  )
}
