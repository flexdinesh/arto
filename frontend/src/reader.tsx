import {
  lazy,
  Suspense,
  memo,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react"
import { Link } from "@tanstack/react-router"
import { RequestError, useSession, useRead, type Session, type Artifact } from "@/api/client"
import { artifactQuery } from "@/api/pages"
import { Load } from "./components/common"
import { Navigation } from "./components/shell"
import { inHome, rememberGroup, useShellPlace } from "./components/place"
import { ArtifactSkeleton } from "./components/skeletons"
import { SearchButton } from "./components/search"
import { Icon, Format, formatLabel } from "./components/icons"
import { Popover, PopoverTrigger, PopoverContent } from "./components/ui/popover"
import { Button } from "./components/ui/button"
import { originFilters, stringifySearch, type Reading } from "./urls"
import { enhance } from "./enhance"
import { GroupPicker, SeriesSteps } from "./reading-order"
import { FileAccess } from "./readers/access"
import { useReaderNavigation } from "./reader-navigation"
import { confirmFile, CopyFile } from "./readers/source/copy-file"
import { copyText } from "../../internal/ui/static/js/clipboard.js"
import { useMedia, MOBILE_QUERY } from "@/lib/responsive"
import { Sheet, SheetContent } from "./components/ui/sheet"
import { ArchiveForm, DeleteDialog, Pickers } from "./management/controls"
import { plainClick } from "../../internal/ui/static/js/viewer.js"

const Inspector = lazy(async () => ({
  default: (await import("./management/inspector")).Inspector,
}))
const MemberAddTo = lazy(async () => ({
  default: (await import("./management/inspector")).MemberAddTo,
}))
const CSVReader = lazy(async () => ({
  default: (await import("./readers/csv")).CSVReader,
}))
const TextReader = lazy(async () => ({
  default: (await import("./readers/text")).TextReader,
}))
const ImageReader = lazy(async () => ({
  default: (await import("./readers/image")).ImageReader,
}))
const HTMLReader = lazy(async () => ({
  default: (await import("./readers/html")).HTMLReader,
}))
const DesignReader = lazy(async () => ({
  default: (await import("./readers/design")).DesignReader,
}))
const JSONReader = lazy(async () => ({
  default: (await import("./readers/json")).JSONReader,
}))
const Slides = lazy(async () => ({
  default: (await import("./readers/presentation/slides")).Slides,
}))
const Diagram = lazy(async () => ({
  default: (await import("./readers/presentation/diagram")).Diagram,
}))
const SourceViewer = lazy(async () => ({
  default: (await import("./readers/source")).SourceViewer,
}))

type Props = { id: string; search: Reading }
export function ReaderPage(props: Props) {
  const session = useSession()
  return (
    <Load query={session} fallback={<ArtifactSkeleton id={props.id} />}>
      {(value) => <Read key={props.id} {...props} session={value} />}
    </Load>
  )
}

function Read({ session, id, search }: Props & { session: Session }) {
  // A deep link must check its version before displaying anything. Opening
  // Source on a mounted reader adds that same version to its own address.
  const [version] = useState(search.file_version)
  const query = useRead(artifactQuery(session, id, { file_version: version, group: search.group }))
  if (
    (query.error instanceof RequestError && query.error.status === 409) ||
    (query.data &&
      search.file_version &&
      (query.data.file || query.data.image) &&
      search.file_version !== String(query.data.version))
  ) {
    const { from, type, focus, panel, group } = search
    return (
      <main id="main" className="empty empty--error" role="alert">
        <h1 className="empty__title">This file changed.</h1>
        <a
          className="btn"
          href={
            "/p/" + encodeURIComponent(id) + stringifySearch({ from, type, focus, panel, group })
          }
        >
          Reload artifact
        </a>
      </main>
    )
  }
  return (
    <Load query={query} fallback={<ArtifactSkeleton id={id} />}>
      {(artifact) => (
        <FileAccess key={artifact.id + "/" + artifact.version}>
          <Reader session={session} artifact={artifact} search={search} />
        </FileAccess>
      )}
    </Load>
  )
}

type ReaderProps = { session: Session; artifact: Artifact; search: Reading }

function Reader({ session, artifact: a, search }: ReaderProps) {
  const current = inHome(session, a.home)
  const back = originFilters(search)
  const fromSearch = back.origin === "search"
  const from = stringifySearch(back).slice(1)
  const group =
    search.group && a.order?.groups[0]?.path.slice(3) === search.group
      ? a.order.groups[0]
      : undefined
  useShellPlace({
    home: a.home,
    nav: group ? rememberGroup(group.path) : "artifacts",
  })
  const mobile = useMedia(MOBILE_QUERY)
  const prose = a.format === "page" || a.format === "markdown"
  const headings = useMemo(() => {
    const doc = document.createElement("template")
    if (prose) doc.innerHTML = a.bodyHtml
    return {
      title: doc.content.firstElementChild?.matches("h1")
        ? doc.content.firstElementChild.textContent.trim()
        : "",
      hasH1: !!doc.content.querySelector("h1"),
      toc: Array.from(doc.content.querySelectorAll("h2[id],h3[id]"), (node) => ({
        id: node.id,
        title: node.textContent,
        sub: node.matches("h3"),
      })),
    }
  }, [a.bodyHtml, prose])
  const hasToc = headings.toc.length > 0
  const nav = useReaderNavigation(a, search, hasToc)
  const { focus, active } = nav
  const [currentHeading, setCurrentHeading] = useState("")
  const wasFocus = useRef(focus)
  useEffect(() => {
    if (wasFocus.current && !focus) {
      document
        .querySelector<HTMLElement>(".art-bar__focus")
        ?.focus({ preventScroll: true })
    }
    wasFocus.current = focus
  }, [focus])
  useEffect(() => {
    if (!hasToc) return
    const update = () => {
      let current = ""
      for (const section of headings.toc) {
        const node = document.getElementById(section.id)
        if (node && node.getBoundingClientRect().top <= 120) current = section.id
      }
      setCurrentHeading(current)
    }
    update()
    window.addEventListener("scroll", update, { passive: true })
    window.addEventListener("resize", update)
    return () => {
      window.removeEventListener("scroll", update)
      window.removeEventListener("resize", update)
    }
  }, [hasToc, headings.toc, a.id])
  const progress = useRef<HTMLSpanElement>(null)
  const showProgress = !focus && (prose || hasToc)
  useEffect(() => {
    if (!showProgress) return
    let frame = 0
    const update = () => {
      frame = 0
      const root = document.documentElement
      const max = root.scrollHeight - window.innerHeight
      const value = max > 0 ? Math.min(1, Math.max(0, window.scrollY / max)) : 0
      if (progress.current) progress.current.style.transform = "scaleX(" + value + ")"
    }
    const onScroll = () => {
      if (!frame) frame = requestAnimationFrame(update)
    }
    update()
    window.addEventListener("scroll", onScroll, { passive: true })
    window.addEventListener("resize", onScroll)
    return () => {
      if (frame) cancelAnimationFrame(frame)
      window.removeEventListener("scroll", onScroll)
      window.removeEventListener("resize", onScroll)
    }
  }, [showProgress, a.id])
  useLayoutEffect(() => {
    document.body.toggleAttribute("data-focus", focus)
    return () => document.body.removeAttribute("data-focus")
  }, [focus])
  useLayoutEffect(() => {
    const anchor = location.hash.slice(1)
    if (anchor) document.getElementById(anchor)?.scrollIntoView()
    else window.scrollTo(0, 0)
  }, [a.id])
  const fullHeader = a.format === "page" || a.format === "slides"
  const state = a.canEdit && !focus && (
    <div className="art-state">
      <span className={a.status === "published" ? "status status--ok" : "status status--idle"}>
        {a.status === "published" ? "Published" : "Draft"}
      </span>
      {!session.local && <span className="status status--plain">{visibility(a.visibility)}</span>}
    </div>
  )
  const addTo = (className: string, label: string) => {
    const link = (
      <AddToLink id={a.id} from={from} group={group?.path.slice(3)} className={className}>
        {label}
      </AddToLink>
    )
    if (a.canEdit) return link
    return (
      session.teamsEnabled && (
        <Suspense fallback={null}>
          <MemberAddTo artifact={a} session={session}>
            {link}
          </MemberAddTo>
        </Suspense>
      )
    )
  }
  const article = (
    <article className="reader" data-post-id={a.id}>
      {a.order && (
        <div className="reader-group">
          <GroupPicker artifact={a} from={from} addTo={addTo} sheet />
          <SeriesSteps artifact={a} from={from} compact />
        </div>
      )}
      {!fullHeader ? (
        <>
          {!headings.hasH1 && <h1 className="visually-hidden">{a.title}</h1>}
          {state}
        </>
      ) : (
        <header className="reader__head">
          {headings.title !== a.title && <h1 className="reader__title">{a.title}</h1>}
          {state}
          <div className="reader__meta">
            <p className="reader__byline">{a.byline}</p>
            <p>
              {a.status === "draft" ? "Draft · updated " : "Updated "}
              <time dateTime={a.updatedAt}>
                {new Date(a.updatedAt).toLocaleDateString("en", {
                  dateStyle: "long",
                })}
              </time>
            </p>
          </div>
          {a.summary && <p className="reader__dek">{a.summary}</p>}
        </header>
      )}
      <Content artifact={a} focus={focus} openSource={nav.openSource} />
      <SeriesSteps artifact={a} from={from} focus={focus} />
      {fullHeader && (
        <footer className="reader__foot">
          <p className="reader__id">
            id <span className="mono">{a.id}</span>
          </p>
        </footer>
      )}
    </article>
  )
  function focusClick(event: React.MouseEvent<HTMLAnchorElement>) {
    if (!plainClick(event)) return
    event.preventDefault()
    nav.toggleFocus()
  }
  const dock = (
    <nav className="focus__dock" aria-label="Focus">
      <a href={nav.focusHref} onClick={focusClick} aria-keyshortcuts="Escape">
        <Icon name="minimize-2" small />
        Exit focus<kbd>Esc</kbd>
      </a>
      {a.copyUrl && <CopyLink value={a.copyUrl} className="focus__copy" />}
    </nav>
  )
  const tools = (
    <div className="art-bar__tools">
      {hasToc && (
        <a
          className="icon-btn art-bar__contents"
          {...nav.panelLink("contents", true)}
          aria-expanded={active === "contents"}
          title="Contents (C)"
          aria-label="Contents"
          aria-keyshortcuts="c"
        >
          <Icon name="list" />
        </a>
      )}
      <a
        className="icon-btn art-bar__focus"
        href={nav.focusHref}
        onClick={focusClick}
        title="Focus (F)"
        aria-label="Focus"
        aria-keyshortcuts="f"
      >
        <Icon name="maximize-2" />
      </a>
      <a
        className="icon-btn art-bar__details"
        {...nav.panelLink("details", true)}
        aria-expanded={active === "details"}
        title="Details (I)"
        aria-label="Details"
        aria-keyshortcuts="i"
      >
        <Icon name="panel-right" />
      </a>
    </div>
  )
  const teamless = a.home === "/admin"
  const panelInline = !!active && !mobile
  const layout = [
    "art",
    panelInline ? "art--panel" : !active && hasToc ? "art--toc" : "",
    a.image ? "art--image" : a.file || a.format === "mermaid" ? "art--flush" : "",
  ].join(" ")
  const contents = hasToc && (
    <ol className="toc__list">
      {headings.toc.map((section) => (
        <li className={section.sub ? "toc__item toc__item--sub" : "toc__item"} key={section.id}>
          <a
            href={"#" + section.id}
            aria-current={currentHeading === section.id ? "location" : undefined}
            onClick={(event) => {
              if (!mobile) return
              event.preventDefault()
              nav.changePanel()
              requestAnimationFrame(() => {
                document.getElementById(section.id)?.scrollIntoView()
              })
            }}
          >
            {section.title}
          </a>
        </li>
      ))}
    </ol>
  )
  const inspector = active && (
    <Suspense
      fallback={
        <p className="inspector" role="status">
          Loading panel…
        </p>
      }
    >
      <Inspector
        artifact={a}
        session={current}
        nav={nav}
        group={group?.path.slice(3)}
        from={from}
        contents={contents}
        about={(a.format === "html" || a.format === "design") && <Body html={a.bodyHtml} markdown={false} about />}
        sheet={mobile}
      />
    </Suspense>
  )
  const panelTitle = active
    ? { details: "Details", revisions: "Revisions", contents: "Contents", about: "About" }[active]
    : ""
  const panelAbout =
    active === "contents"
      ? `${headings.toc.length} ${headings.toc.length === 1 ? "section" : "sections"}`
      : active === "about"
        ? a.title
        : [
            formatLabel(a.format),
            a.status === "published" ? "Published" : "Draft",
            ...(session.local ? [] : [visibility(a.visibility)]),
            "v" + a.version,
          ].join(" · ")
  const panelSheet =
    mobile && active ? (
      <Sheet
        open
        onOpenChange={(open) => {
          if (!open) nav.changePanel()
        }}
      >
        <SheetContent title={panelTitle} about={panelAbout}>
          <div className="inspector-sheet">{inspector}</div>
        </SheetContent>
      </Sheet>
    ) : null
  const focused = a.image ? "focus focus--image" : "focus"
  const bar = (
    <nav className="art-bar" aria-label="Artifact controls">
      {!teamless && <Navigation />}
      {group ? (
        <Link
          className="icon-btn art-bar__back"
          aria-label={"Back to " + group.title}
          to={group.path}
          search={{ from, sort: search.sort }}
        >
          <Icon name="arrow-left" />
        </Link>
      ) : fromSearch ? (
        <Link
          className="icon-btn art-bar__back"
          to={a.home + "search"}
          search={{
            q: back.q,
            type: back.type,
            status: back.status,
            visibility: back.visibility,
            archived: back.archived,
            scope: back.scope,
          }}
          aria-label="Back to search"
        >
          <Icon name="arrow-left" />
        </Link>
      ) : (
        <Link
          className="icon-btn art-bar__back"
          to={a.home}
          reloadDocument={teamless}
          search={teamless ? {} : back}
          aria-label={teamless ? "Admin" : "Back to artifacts"}
        >
          <Icon name="arrow-left" />
        </Link>
      )}
      <span className="art-bar__title">
        <Format format={a.format} />
        <bdi className="art-bar__name" title={a.title}>
          {a.title}
        </bdi>
      </span>
      {a.order && (
        <div className="art-bar__group">
          <GroupPicker artifact={a} from={from} addTo={addTo} />
          <SeriesSteps artifact={a} from={from} compact />
        </div>
      )}
      <div className="art-bar__end">
        {a.canEdit && (
          <div className="art-bar__pickers">
            <Pickers
              artifact={a}
              session={current}
              from={from}
              group={group?.path.slice(3)}
              panel={active ?? (search.panel === "none" ? "none" : undefined)}
            />
          </div>
        )}
        {tools}
        {!teamless && <SearchButton />}
        <Actions
          artifact={a}
          nav={nav}
          from={from}
          group={group?.path.slice(3)}
          session={current}
          mobile={mobile}
        />
      </div>
      {showProgress && <span className="reader-progress" aria-hidden="true" ref={progress} />}
    </nav>
  )
  return (
    <>
      <title>{a.title + " · Arto"}</title>
      <main className={focus ? focused : "art-page"} id="main">
        {focus ? dock : bar}
        {!focus && a.archivedAt && (
          <div className="art-archived" role="note">
            <Icon name="archive" small />
            <p className="art-archived__text">
              <strong>
                Archived{" "}
                <time dateTime={a.archivedAt}>
                  {new Date(a.archivedAt).toLocaleDateString("en", { dateStyle: "medium" })}
                </time>
              </strong>{" "}
              Hidden from the library and search.
              {!mobile && a.visibility !== "private" && " Links still open it."}
            </p>
            <ArchiveForm artifact={a} from={from} className="btn--sm" small />
          </div>
        )}
        <Suspense
          fallback={
            <p className="empty" role="status">
              Loading artifact…
            </p>
          }
        >
          <div className={focus ? undefined : layout}>
            {panelInline && active !== "about" && inspector}
            <div className={focus ? undefined : "art__main"}>
              {a.screens ? (
                <DesignReader
                  id={a.id}
                  title={a.title}
                  version={a.version}
                  screens={a.screens}
                  view={search}
                  onView={nav.showDesign}
                />
              ) : a.format === "html" ? (
                <>
                  {state}
                  <HTMLReader
                    id={a.id}
                    title={a.title}
                    explanationHtml={a.bodyHtml}
                    copyUrl={a.copyUrl}
                    focus={focus}
                    about={focus && nav.about}
                    onAboutChange={nav.setAbout}
                  />
                </>
              ) : (
                <div className={focus ? "focus__col" : "art__col"}>{article}</div>
              )}
            </div>
            {panelInline && active === "about" && inspector}
            {!focus && !active && hasToc && (
              <aside className="toc art__toc" aria-label="On this page">
                <h2 className="toc__title">On this page</h2>
                {contents}
              </aside>
            )}
          </div>
        </Suspense>
        {panelSheet}
      </main>
      {nav.source && (
        <Suspense
          fallback={
            <p className="empty" role="status">
              Loading source…
            </p>
          }
        >
          <SourceViewer
            session={current}
            id={a.id}
            title={a.title}
            format={a.format}
            downloadUrl={a.downloadUrl}
            query={nav.sourceQuery}
            onClose={nav.closeSource}
            onPage={nav.pageSource}
            json={a.file?.format === "json" ? a.file : undefined}
            sizeBytes={a.file?.sizeBytes}
            formulaCells={a.file?.format === "csv" ? a.file.formulaCells : undefined}
          />
        </Suspense>
      )}
    </>
  )
}

function Content({
  artifact,
  focus,
  openSource,
}: {
  artifact: Artifact
  focus: boolean
  openSource: (offset?: number) => void
}) {
  const { file, image, format, bodyHtml: html, title, copyUrl } = artifact
  if (file?.format === "json")
    return <JSONReader file={file} focus={focus} openSource={openSource} />
  if (file?.format === "csv") return <CSVReader file={file} focus={focus} openSource={openSource} />
  if (file) return <TextReader file={file} focus={focus} />
  if (image) return <ImageReader image={image} focus={focus} />
  if (format === "slides")
    return <Slides html={html} title={title} copyUrl={copyUrl} focus={focus} />
  if (format === "mermaid")
    return <Diagram html={html} title={title} copyUrl={copyUrl} focus={focus} />
  if (format === "markdown" || format === "page")
    return <Body html={html} markdown={format === "markdown"} />
  return <p role="alert">Artifact unavailable.</p>
}

function visibility(value: string) {
  return value === "link" ? "Unlisted" : value === "team" ? "Team" : "Private"
}

const Body = memo(function Body({
  html,
  markdown,
  about,
}: {
  html: string
  markdown: boolean
  about?: boolean
}) {
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (ref.current) return enhance(ref.current)
  }, [html])
  // Only Go's sanitized prose and HTML explanations reach this boundary.
  return (
    <div
      ref={ref}
      data-zoomable=""
      className={
        about
          ? "prose inspector__prose"
          : markdown
            ? "md-file__body prose prose--md"
            : "reader__body prose"
      }
      dangerouslySetInnerHTML={{ __html: html }}
    />
  )
})

function AddToLink({
  id,
  from,
  group,
  children,
  ...props
}: {
  id: string
  from: string
  group?: string
  className: string
  children: ReactNode
  onClick?: () => void
}) {
  return (
    <Link to={"/p/" + id + "/add-to"} search={{ from, group }} {...props}>
      <Icon name="plus" small />
      {children}
    </Link>
  )
}

function Actions({
  artifact: a,
  nav,
  from,
  group,
  session,
  mobile,
}: {
  artifact: Artifact
  nav: ReturnType<typeof useReaderNavigation>
  from: string
  group?: string
  session: Session
  mobile: boolean
}) {
  const [open, setOpen] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const revisions = nav.panelLink("revisions")
  const trigger = useRef<HTMLButtonElement>(null)
  const formulaCells = a.file?.format === "csv" ? a.file.formulaCells : 0
  const facts = [
    formatLabel(a.format),
    a.status === "published" ? "Published" : "Draft",
    ...(session.local ? [] : [visibility(a.visibility)]),
    "v" + a.version,
  ].join(" · ")
  const close = () => {
    setOpen(false)
    trigger.current?.focus({ preventScroll: true })
  }
  const items = (
    <>
      {mobile && (
        <Button
          variant="plain"
          className="menu__item"
          onClick={() => {
            setOpen(false)
            nav.changePanel("details")
          }}
        >
          <Icon name="panel-right" small />
          Details and sharing
        </Button>
      )}
      {a.hasSource && (
        <a
          className="menu__item"
          href={nav.sourceHref}
          aria-keyshortcuts="u"
          onClick={(event) => {
            if (!plainClick(event)) return
            event.preventDefault()
            setOpen(false)
            trigger.current?.focus({ preventScroll: true })
            nav.openSource()
          }}
        >
          <Icon name="code-xml" small />
          View source{!mobile && <kbd>U</kbd>}
        </a>
      )}
      {a.canCopy && !a.image && (
        <CopyFile downloadUrl={a.downloadUrl} stored={!!a.file} formulaCells={formulaCells} />
      )}
      <a
        className="menu__item"
        href={a.downloadUrl}
        download
        onClick={(event) => {
          if (!confirmFile(formulaCells)) event.preventDefault()
        }}
      >
        <Icon name="download" small />
        Download
      </a>
      {a.image && (
        <p className="menu__note">
          The original may contain embedded location or device information.
        </p>
      )}
      {formulaCells > 0 && (
        <p className="menu__note">
          Contains formula-like cells. Spreadsheet apps may evaluate them.
        </p>
      )}
      {a.canEdit && (
        <>
          {!mobile && <hr className="menu__rule" />}
          {a.copyUrl && <CopyLink value={a.copyUrl} />}
          <AddToLink
            id={a.id}
            from={from}
            group={group}
            className="menu__item"
            onClick={() => setOpen(false)}
          >
            Add to collection or series…
          </AddToLink>
          <Link
            className="menu__item"
            to={"/p/" + a.id + "/metadata/edit"}
            search={{ from, group }}
            onClick={() => setOpen(false)}
          >
            <Icon name="file-text" small />
            Edit metadata
          </Link>
          <a
            className="menu__item"
            href={revisions.href}
            onClick={(event) => {
              if (!plainClick(event)) return
              setOpen(false)
              trigger.current?.focus({ preventScroll: true })
              revisions.onClick(event)
            }}
          >
            <Icon name="history" small />
            Revisions{mobile ? "" : <span className="menu__version">v{a.version}</span>}
          </a>
        </>
      )}
      {!a.canEdit && session.teamsEnabled && open && (
        <Suspense fallback={null}>
          <MemberAddTo artifact={a} session={session}>
            <hr className="menu__rule" />
            <AddToLink id={a.id} from={from} group={group} className="menu__item">
              Add to collection or series…
            </AddToLink>
          </MemberAddTo>
        </Suspense>
      )}
      {a.canDelete && (
        <>
          {!mobile && <hr className="menu__rule" />}
          <ArchiveForm artifact={a} from={from} className="menu__item" />
          <Button
            variant="plain"
            className="menu__item menu__item--danger"
            onClick={() => {
              setOpen(false)
              setDeleting(true)
            }}
          >
            <Icon name="trash-2" small />
            Delete…
          </Button>
        </>
      )}
    </>
  )
  if (mobile)
    return (
      <>
        <Button
          ref={trigger}
          variant="icon"
          className="icon-btn art-bar__more"
          aria-label="More actions"
          aria-haspopup="dialog"
          onClick={() => setOpen(true)}
        >
          <Icon name="ellipsis" />
        </Button>
        <Sheet open={open} onOpenChange={(next) => (next ? setOpen(true) : close())}>
          <SheetContent title="Artifact actions" about={facts}>
            <div className="sheet__list sheet__actions">{items}</div>
          </SheetContent>
        </Sheet>
        {deleting && (
          <DeleteDialog
            artifact={a}
            local={session.local}
            from={from}
            onClose={() => {
              setDeleting(false)
              trigger.current?.focus({ preventScroll: true })
            }}
          />
        )}
      </>
    )
  return (
    <div className="pick pick--end">
      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger ref={trigger} className="icon-btn art-bar__more" aria-label="More actions">
          <Icon name="ellipsis" />
        </PopoverTrigger>
        <PopoverContent className="menu" aria-label="More actions">
          {items}
        </PopoverContent>
      </Popover>
      {deleting && (
        <DeleteDialog
          artifact={a}
          local={session.local}
          from={from}
          onClose={() => {
            setDeleting(false)
            trigger.current?.focus({ preventScroll: true })
          }}
        />
      )}
    </div>
  )
}
function CopyLink({ value, className = "menu__item" }: { value: string; className?: string }) {
  const [feedback, setFeedback] = useState("")
  useEffect(() => {
    if (feedback) {
      const timer = setTimeout(() => setFeedback(""), 1800)
      return () => clearTimeout(timer)
    }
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
    <Button variant="plain" className={className} onClick={copy} aria-live="polite">
      <Icon name="link" small />
      {feedback || "Copy link"}
    </Button>
  )
}
