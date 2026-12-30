import { Fragment, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react"
import { RequestError, useData, type Artifact, type Session } from "@/api/client"
import { Age } from "@/components/common"
import { Icon, Format, formatLabel } from "@/components/icons"
import { Button } from "@/components/ui/button"
import type { Panel, useReaderNavigation } from "@/reader-navigation"
import { useFileRevoke } from "@/readers/access"
import { Link } from "@tanstack/react-router"
import { copyText } from "../../../internal/ui/static/js/clipboard.js"
import { Pickers, teamName } from "./controls"
import { detailsSchema, type Details } from "./schema"

type Context = { artifact: Artifact; session: Session; from: string; group?: string }
type Props = Context & {
  nav: ReturnType<typeof useReaderNavigation>
  contents: ReactNode
  about: ReactNode
  sheet?: boolean
}

function useDetails({ artifact, session }: Pick<Context, "artifact" | "session">) {
  const query = useData(
    session,
    "/_/api/v1/artifacts/" + artifact.id + "/details",
    detailsSchema,
    "read",
  )
  const revoke = useFileRevoke()
  useLayoutEffect(() => {
    if (query.error instanceof RequestError) revoke(query.error.status)
  }, [query.error, revoke])
  return query
}

// Team membership can't be inferred from the reader's home (a signed-in
// public reader can have a home in another team).
export function MemberAddTo({
  children,
  ...props
}: Pick<Context, "artifact" | "session"> & { children: ReactNode }) {
  const { data } = useDetails(props)
  return data?.canGroup && data.version === props.artifact.version ? children : null
}

const names = { details: "Details", revisions: "Revisions", contents: "Contents", about: "About" }
export function Inspector(props: Props) {
  const { artifact: a, nav, contents, about, sheet = false } = props
  const panel = nav.active
  const aside = useRef<HTMLElement>(null)
  const sheetBody = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    const node = sheet ? sheetBody.current : aside.current
    if (!node) return
    if (sheet) {
      node.focus({ preventScroll: true })
      return
    }
    if (panel !== "about" || nav.explicitAbout) {
      node.scrollTop = 0
      node.focus({ preventScroll: true })
      if (matchMedia("(max-width: 63.999rem)").matches) node.scrollIntoView({ block: "start" })
    }
  }, [panel, nav.explicitAbout, sheet])
  if (!panel) return null

  function tab(value: Panel) {
    return (
      <a {...nav.panelLink(value)} aria-current={panel === value ? "page" : undefined}>
        {names[value]}
        {value === "revisions" && <span className="inspector__n">{a.version}</span>}
      </a>
    )
  }

  const body =
    panel === "about" ? (
      <section className="inspector__sec">
        <h2 className="inspector__title">{a.title}</h2>
        <p className="reader__byline">{a.byline}</p>
        {about}
      </section>
    ) : panel === "contents" ? (
      <section className="inspector__sec">
        {!sheet && <h2 className="inspector__label">On this page</h2>}
        {contents}
      </section>
    ) : (
      <Metadata {...props} panel={panel} />
    )

  if (sheet)
    return (
      <div ref={sheetBody} tabIndex={-1} className="inspector inspector--sheet">
        {body}
      </div>
    )

  return (
    <aside ref={aside} tabIndex={-1} className="inspector" aria-label={names[panel]}>
      <nav className="inspector__tabs" aria-label="Panel">
        {about && tab("about")}
        {tab("details")}
        {a.canEdit && tab("revisions")}
        {contents && tab("contents")}
        <Button variant="icon" aria-label="Close panel" onClick={() => nav.changePanel()}>
          <Icon name="x" />
        </Button>
      </nav>
      {body}
    </aside>
  )
}

function Metadata(props: Context & { panel: "details" | "revisions" }) {
  const { artifact: a, panel } = props
  const { data, error, refetch } = useDetails(props)
  if (error)
    return (
      <div className="inspector__sec" role="alert">
        Couldn’t load {names[panel].toLowerCase()}.{" "}
        <Button onClick={() => void refetch()}>Try again</Button>
      </div>
    )
  if (!data)
    return (
      <p className="inspector__sec" role="status">
        Loading {names[panel].toLowerCase()}…
      </p>
    )
  if (data.version !== a.version || !!data.owner !== a.canEdit)
    return (
      <p className="inspector__sec" role="alert">
        This artifact changed. <a href={location.href}>Reload artifact</a>
      </p>
    )
  if (panel === "revisions")
    return data.owner && <Revisions {...props} entries={data.owner.revisions} />
  return <Facts {...props} data={data} />
}

function At({ date }: { date: string }) {
  return (
    <time dateTime={date}>
      {new Date(date).toLocaleString("en", { dateStyle: "medium", timeStyle: "short" })}
    </time>
  )
}

function CopyValue({
  value,
  label,
  link = false,
}: {
  value: string
  label: string
  link?: boolean
}) {
  const [feedback, setFeedback] = useState("")
  useEffect(() => {
    if (!feedback) return
    const timer = setTimeout(() => setFeedback(""), 1800)
    return () => clearTimeout(timer)
  }, [feedback])
  async function copy() {
    try {
      await copyText(value)
      setFeedback("Copied")
    } catch {
      setFeedback("Copy failed")
    }
  }
  return (
    <span className="copy-inline">
      {link && /^https?:\/\//i.test(value) ? (
        <a className="mono" href={value}>
          {value}
        </a>
      ) : (
        <span className="mono">{value}</span>
      )}
      <Button
        variant="icon"
        className="copy-btn"
        aria-label={label}
        title={feedback || label}
        onClick={copy}
      >
        <Icon name={feedback === "Copied" ? "check" : "copy"} small />
      </Button>
      <span className="visually-hidden" role="status">
        {feedback}
      </span>
    </span>
  )
}

function Facts({ artifact: a, session, from, group, data }: Context & { data: Details }) {
  const { owner, fileName, canonical, cover, publishedAt } = data
  const fileOrHTML = fileName !== "" || a.format === "html" || a.format === "design"
  return (
    <>
      <section className="inspector__sec" aria-label="Artifact metadata">
        {fileName && !a.image && <h2 className="inspector__title">{a.title}</h2>}
        {!owner?.preview && a.summary && <p className="inspector__prose">{a.summary}</p>}
        {fileOrHTML && <p className="reader__byline">{a.byline}</p>}
        <dl className="meta-list">
          <dt>Format</dt>
          <dd className="meta-list__format">
            <Format format={a.format} />
            {formatLabel(a.format)}
          </dd>
          {data.facts.map(({ label, value }) => (
            <Fragment key={label}>
              <dt>{label}</dt>
              <dd
                className={
                  label === "SHA-256"
                    ? "mono text-file__digest"
                    : label === "Media type"
                      ? "mono"
                      : undefined
                }
              >
                {value}
              </dd>
            </Fragment>
          ))}
          {fileName && (
            <>
              <dt>File</dt>
              <dd className="mono">{fileName}</dd>
            </>
          )}
          {publishedAt && (
            <>
              <dt>First published</dt>
              <dd>
                <At date={publishedAt} />
              </dd>
            </>
          )}
          {(owner || fileOrHTML) && (
            <>
              <dt>Updated</dt>
              <dd>
                <At date={a.updatedAt} />
              </dd>
            </>
          )}
          {owner && (
            <>
              <dt>Created</dt>
              <dd>
                <At date={owner.createdAt} />
              </dd>
              <dt>Version</dt>
              <dd>v{a.version}</dd>
              <dt>ID</dt>
              <dd>
                <CopyValue value={a.id} label="Copy artifact ID" />
              </dd>
              {owner.slug && (
                <>
                  <dt>Slug</dt>
                  <dd className="mono">{owner.slug}</dd>
                </>
              )}
              {session.local && a.copyUrl && (
                <>
                  <dt>Link</dt>
                  <dd>
                    <CopyValue value={a.copyUrl} label="Copy artifact link" />
                    <span className="meta-list__hint">Opens in Arto on this machine.</span>
                  </dd>
                </>
              )}
            </>
          )}
          {cover && (
            <>
              <dt>Cover</dt>
              <dd>
                <a className="mono" href={cover}>
                  {cover.replace(/^https?:\/\//, "")}
                </a>
              </dd>
            </>
          )}
          {canonical && (
            <>
              <dt>Canonical</dt>
              <dd>
                <a href={canonical}>{canonical.replace(/^https?:\/\//, "")}</a>
              </dd>
            </>
          )}
        </dl>
        {owner && (
          <Link className="btn" to={"/p/" + a.id + "/metadata/edit"} search={{ from, group }}>
            Edit metadata
          </Link>
        )}
      </section>
      {a.order && (
        <section className="inspector__sec">
          <h2 className="inspector__label">Collections and series</h2>
          <ul className="in-groups" role="list">
            {a.order.groups.map((group, i) => (
              <li key={group.path}>
                <Link className="in-groups__link" to={group.path} search={{ from }}>
                  <Icon name={group.path.startsWith("/s/") ? "series" : "folder"} />
                  <span className="in-groups__name">{group.title}</span>
                  {i === 0 && a.order && (
                    <span className="in-groups__place">
                      {a.order.part
                        ? "Part " + a.order.part + " of " + a.order.items.length
                        : a.order.items.length +
                          (a.order.items.length === 1 ? " artifact" : " artifacts")}
                    </span>
                  )}
                </Link>
              </li>
            ))}
          </ul>
        </section>
      )}
      {owner && (
        <section className="inspector__sec" aria-labelledby="sharing">
          <h2 className="inspector__label" id="sharing">
            {session.local ? "Status" : "Sharing"}
          </h2>
          <div className="inspector__pickers">
            <Pickers artifact={a} session={session} from={from} group={group} panel="details" />
          </div>
          {!session.local && (
            <>
              {a.image && (
                <p className="muted share__none">
                  Readers can download the original. It may contain embedded location or device
                  information.
                </p>
              )}
              {owner.preview ? (
                <div className="share">
                  <figure className="link-preview">
                    <img
                      className="link-preview__img"
                      src={owner.preview.image}
                      alt={"Link preview of " + owner.preview.title}
                      width="1200"
                      height="630"
                      loading="lazy"
                      decoding="async"
                    />
                  </figure>
                  <p className="share__title">{owner.preview.title}</p>
                  {owner.preview.description && (
                    <p className="inspector__prose">{owner.preview.description}</p>
                  )}
                </div>
              ) : (
                <p className="muted share__none">
                  {a.copyUrl
                    ? "Team artifacts show no link preview. Members of " +
                      teamName(session) +
                      " open it at this link once signed in."
                    : "Private artifacts and drafts show no link preview."}
                </p>
              )}
              {a.copyUrl && (
                <p className="share__link">
                  <CopyValue label="Copy link" value={a.copyUrl} link />
                </p>
              )}
            </>
          )}
        </section>
      )}
    </>
  )
}

function Revisions({
  artifact: a,
  session,
  from,
  entries,
  group,
}: Context & { entries: NonNullable<Details["owner"]>["revisions"] }) {
  return (
    <section className="inspector__sec" aria-label="Version history">
      <ol className="rev-rail">
        {entries.map((r) => {
          const path = "/p/" + a.id + "/revisions/" + r.version
          return (
            <li key={r.version} className="rev" aria-current={r.version === a.version || undefined}>
              <span className="rev__v">
                <Link to={path} search={{ from, group }}>
                  Version {r.version}
                </Link>
              </span>
              <span className="rev__when">
                <Age date={r.createdAt} />
              </span>
              {r.version > 1 && (
                <Link
                  aria-label={"Changes in v" + r.version}
                  className="rev__diff"
                  to={path + "/diff"}
                  search={{ from, group }}
                >
                  Changes
                </Link>
              )}
              <p className="rev__note">
                {r.status === "published" ? (
                  <span className="status status--ok">Published</span>
                ) : (
                  <span className="status status--idle">Draft</span>
                )}
                {!session.local && (
                  <span className="status status--plain">
                    <Icon
                      name={
                        r.visibility === "team"
                          ? "users"
                          : r.visibility === "link"
                            ? "link"
                            : "lock"
                      }
                      small
                    />
                    {r.visibility === "team"
                      ? "Team"
                      : r.visibility === "link"
                        ? "Unlisted"
                        : "Private"}
                    {r.team && " · " + r.team}
                  </span>
                )}
                <span className={r.note ? "rev__text" : "rev__text muted"}>
                  {r.note || "No note"}
                </span>
              </p>
              {r.via && <p className="rev__via">via {r.via}</p>}
            </li>
          )
        })}
      </ol>
    </section>
  )
}
