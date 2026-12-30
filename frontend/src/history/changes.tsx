import { Fragment } from "react"
import { formatLabel } from "@/components/icons"
import type { Diff, Lines } from "./schema"
import type { HistorySearch } from "./search"
import { FileView, PageLink } from "./file"

export function Fields({ fields }: { fields: Diff["fields"] }) {
  return (
    <section>
      <div className="section__head">
        <h2 className="section__title">Fields</h2>
      </div>
      <dl className="meta-list">
        {fields.map((f) => (
          <Fragment key={f.label}>
            <dt>{f.label}</dt>
            <dd>
              {f.unavailable ? (
                <span className="muted">Older value unavailable</span>
              ) : !f.changed ? (
                <span className="muted">Unchanged</span>
              ) : (
                <>
                  <del className="change change--del">
                    <span className="change__mark" aria-hidden="true">
                      -
                    </span>
                    <span className="visually-hidden">Was </span>
                    <span className="change__text">{f.was || f.emptyText}</span>
                  </del>
                  <ins className="change">
                    <span className="change__mark" aria-hidden="true">
                      +
                    </span>
                    <span className="visually-hidden">Now </span>
                    <span className="change__text">{f.now || f.emptyText}</span>
                  </ins>
                </>
              )}
            </dd>
          </Fragment>
        ))}
      </dl>
    </section>
  )
}

function Code({ lines, kind, version }: { lines: Lines; kind: string; version: number }) {
  return (
    <div className="diff">
      <div className="code-block" data-lang={kind + " · v" + (version - 1) + " → v" + version}>
        <pre>
          <code>
            {lines.rows.map((row, i) => {
              if (row.gap)
                return (
                  <span className="diff__gap" key={i}>
                    {row.gap} unchanged {row.gap === 1 ? "line" : "lines"}
                  </span>
                )
              const Tag = row.kind || "span"
              return (
                <Tag
                  key={i}
                  className={
                    row.kind === "ins"
                      ? "diff__ln diff__ln--ins"
                      : row.kind === "del"
                        ? "diff__ln diff__ln--del"
                        : "diff__ln"
                  }
                >
                  <span className="diff__num" aria-hidden="true">
                    {row.old || ""}
                  </span>
                  <span className="diff__num" aria-hidden="true">
                    {row.new || ""}
                  </span>
                  <span className="diff__mark" aria-hidden="true">
                    {row.kind === "ins" ? "+" : row.kind === "del" ? "-" : " "}
                  </span>
                  {row.kind && (
                    <span className="visually-hidden">
                      {row.kind === "ins" ? "Added " : "Removed "}
                    </span>
                  )}
                  {row.continued && <span className="visually-hidden">Continued line </span>}
                  <span className="diff__text">{row.text || " "}</span>
                </Tag>
              )
            })}
          </code>
        </pre>
      </div>
    </div>
  )
}

function Summary({ lines }: { lines: Lines }) {
  return (
    <span className="muted">
      {lines.added} {lines.added === 1 ? "line" : "lines"} added, {lines.removed} removed
    </span>
  )
}
function Section({ lines, kind, version }: { lines: Lines; kind: string; version: number }) {
  return (
    <>
      <div className="section__head">
        <h2 className="section__title">{kind}</h2>
        <Summary lines={lines} />
      </div>
      {lines.added || lines.removed ? (
        <Code lines={lines} kind={kind} version={version} />
      ) : (
        <p className="muted">
          {kind} unchanged from v{version - 1}.
        </p>
      )}
    </>
  )
}

export function Changes({ data, search }: { data: Diff; search: HistorySearch }) {
  const { file, version, format } = data
  if (!file)
    return (
      <>
        {data.body && (
          <Section
            lines={data.body}
            kind={format === "mermaid" ? "Mermaid" : "Markdown"}
            version={version}
          />
        )}
        {data.html && <Section lines={data.html} kind="HTML" version={version} />}
      </>
    )
  const kind = formatLabel(format)
  return (
    <>
      <div className="section__head">
        <h2 id="diff-h" className="section__title">
          {kind}
          {format !== "image" && " source"}
        </h2>
        {!file.large && !file.unchanged && format !== "image" && <Summary lines={file} />}
      </div>
      {file.unchanged ? (
        <p className="muted">The original bytes are unchanged.</p>
      ) : file.large ? (
        <p className="muted">
          This change exceeds the inline diff limit. Compare the paged originals below.
        </p>
      ) : (
        !file.added &&
        !file.removed &&
        format !== "image" && (
          <p className="muted">
            The lines read the same. Compare the originals for encoding or line-ending changes.
          </p>
        )
      )}
      <div className="text-file-compare">
        <FileView file={file.before} side="before_" format={format} search={search} />
        <FileView file={file.after} side="after_" format={format} search={search} />
      </div>
      {(file.added > 0 || file.removed > 0) && <Code lines={file} version={version} kind={kind} />}
      {(file.previous || file.next) && (
        <nav className="text-file__pager" aria-label="Line changes">
          <PageLink url={file.previous} search={search}>
            Previous changes
          </PageLink>
          <PageLink url={file.next} search={search}>
            Next changes
          </PageLink>
        </nav>
      )}
    </>
  )
}
