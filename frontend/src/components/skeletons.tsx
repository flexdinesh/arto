import { Icon } from "./icons"
import { useLayout, type Layout } from "./library-layout"
import { SearchButton } from "./search"
import { Navigation } from "./shell"
import { opening, searchText, useLeaf, type SkeletonKind } from "./place"

// React counterparts of Go's ui-page-skeleton partials, on the same markup.
// They fill only the main region; the shell around them stays mounted.

export type Width = "full" | "xs" | "s" | "m" | "l" | "xl"
type Shape = "line" | "mark" | "glyph" | "control" | "value"

const widths: Record<Width, string> = {
  full: "",
  xs: " skeleton--xs",
  s: " skeleton--s",
  m: " skeleton--m",
  l: " skeleton--l",
  xl: " skeleton--xl",
}
const shapes: Record<Shape, string> = {
  line: "",
  mark: " skeleton--mark",
  glyph: " skeleton--glyph",
  control: " skeleton--control",
  value: " skeleton--value",
}

export function Skeleton({ shape = "line", width = "full" }: { shape?: Shape; width?: Width }) {
  return <span className={"skeleton" + shapes[shape] + widths[width]} aria-hidden="true" />
}

function Status() {
  return (
    <p className="visually-hidden" role="status">
      Loading…
    </p>
  )
}

const rows: Width[] = ["m", "s", "l", "m", "xl", "s", "m", "l", "m", "s", "l", "m"]
const images: Width[] = ["m", "s", "l", "m", "l", "s", "m", "s", "l", "m", "s", "m"]

export function LibraryRows({ layout }: { layout: Layout }) {
  return (
    <ul className="lib-list" aria-hidden="true">
      {rows.map((width, index) =>
        layout === "preview" ? (
          <li className="lib-row lib-row--preview lib-row--pending" key={index}>
            <div className="lib-pic skeleton-box" />
            <div className="cell-title">
              <Skeleton width={width} />
              <div className="lib-facts">
                <Skeleton width="xs" />
              </div>
            </div>
          </li>
        ) : (
          <li className="lib-row lib-row--pending" key={index}>
            <span className="lib-tile skeleton-box" />
            <div className="cell-title">
              <Skeleton width={width} />
              <div className="lib-facts">
                <Skeleton shape="value" />
              </div>
            </div>
          </li>
        ),
      )}
    </ul>
  )
}

function Head({ title, tools = false }: { title?: string; tools?: boolean }) {
  return (
    <header className={tools ? "page-head lib__heading" : "page-head"}>
      <Navigation />
      <div className="page-head__text">
        <p className="page-head__title">{title ?? <Skeleton shape="control" />}</p>
      </div>
      <div className="page-head__actions">
        <SearchButton />
        {tools && (
          <>
            <div className="lib__filters" aria-hidden="true">
              {[1, 2, 3, 4].map((n) => (
                <Skeleton shape="control" key={n} />
              ))}
            </div>
            <span className="lib__sheet icon-btn" aria-hidden="true">
              <Icon name="filter" />
            </span>
          </>
        )}
      </div>
    </header>
  )
}

export function LibrarySkeleton({
  title,
  layout = "compact",
}: {
  title?: string
  layout?: Layout
}) {
  return (
    <main id="main" className="shell-page lib" aria-busy="true">
      <Status />
      <Head title={title} tools />
      <div className="lib-mobile lib-mobile--skeleton" aria-hidden="true">
        <Skeleton shape="control" />
        <Skeleton shape="control" />
      </div>
      <LibraryRows layout={layout} />
    </main>
  )
}

export function MediaSkeleton() {
  return (
    <main id="main" className="shell-page" aria-busy="true">
      <Status />
      <Head title="Media" />
      <div className="lib-mobile lib-mobile--skeleton" aria-hidden="true">
        <Skeleton shape="control" />
      </div>
      <ul className="media-grid" aria-hidden="true">
        {images.map((width, index) => (
          <li className="media-item" key={index}>
            <div className="media-item__thumb skeleton-box" />
            <span className="media-item__title">
              <Skeleton width={width} />
            </span>
            <span className="media-item__facts">
              <Skeleton width="s" />
            </span>
          </li>
        ))}
      </ul>
    </main>
  )
}

export function MediaItemSkeleton() {
  return (
    <main id="main" className="shell-page" aria-busy="true">
      <Head title="Media" />
      <div className="empty" role="status">
        Loading image…
      </div>
    </main>
  )
}

export function FormSkeleton({ title }: { title?: string }) {
  return (
    <main id="main" className="shell-page" aria-busy="true">
      <Status />
      <Head title={title} />
      <SectionBody />
    </main>
  )
}

const sectionLines: Width[] = ["l", "xl", "m"]

// A settings or admin body below its real bar and tabs.
export function SectionBody() {
  return (
    <div className="settings-section" aria-hidden="true">
      <header>
        <Skeleton width="m" />
        <Skeleton width="xl" />
      </header>
      <div className="settings-stack">
        {sectionLines.map((width) => (
          <div key={width}>
            <Skeleton width={width} />
          </div>
        ))}
        <div>
          <Skeleton shape="control" />
        </div>
      </div>
    </div>
  )
}

export function SectionSkeleton() {
  return (
    <main id="main" className="shell-page" aria-busy="true">
      <Status />
      <Head />
      <div className="section-nav" aria-hidden="true">
        <div className="section-nav__list">
          {[1, 2, 3, 4].map((n) => (
            <span className="section-nav__link" key={n}>
              <Skeleton shape="value" />
            </span>
          ))}
        </div>
      </div>
      <SectionBody />
    </main>
  )
}

const paragraphs: Width[][] = [
  ["xl", "xl", "xl", "m"],
  ["xl", "l", "xl", "xl", "s"],
  ["xl", "xl", "l"],
]

// Formats whose reader fills the page rather than a reading column.
const framed = new Set(["html", "design", "image", "mermaid", "txt", "log", "json", "csv"])

export function ArtifactSkeleton({ id, frame }: { id?: string; frame?: boolean }) {
  const hint = opening(id)
  const filled = frame ?? (hint ? framed.has(hint.format) : false)
  const title = hint?.title ?? ""
  return (
    <main id="main" className="art-page" aria-busy="true">
      <Status />
      <div className="art-bar">
        <Navigation />
        <span className="icon-btn art-bar__back" aria-hidden="true">
          <Icon name="arrow-left" />
        </span>
        <span className="art-bar__title" aria-hidden="true">
          <span className="art-bar__name">{title}</span>
        </span>
        <div className="art-bar__end" aria-hidden="true">
          {[1, 2, 3].map((n) => (
            <span className="icon-btn" key={n}>
              <Skeleton shape="glyph" />
            </span>
          ))}
        </div>
        <div className="art-bar__sub" aria-hidden="true">
          <span className="art-bar__crumb">
            <Icon name="arrow-left" small />
            Artifacts
          </span>
        </div>
      </div>
      <div className="art">
        <div className="art__main">
          {filled ? (
            <>
              <p className="visually-hidden">{title}</p>
              <div className="art__frame skeleton-box" aria-hidden="true" />
            </>
          ) : (
            <div className="art__col">
              <div className="reader">
                <div className="reader__head">
                  <p className="reader__title">{title}</p>
                  <div className="reader__meta" aria-hidden="true">
                    <Skeleton width="m" />
                  </div>
                </div>
                <div className="prose" aria-hidden="true">
                  {paragraphs.map((lines, index) => (
                    <p key={index}>
                      {lines.map((width, line) => (
                        <Skeleton width={width} key={line} />
                      ))}
                    </p>
                  ))}
                </div>
              </div>
            </div>
          )}
        </div>
      </div>
    </main>
  )
}

export function libraryTitle(show?: string) {
  return show === "collections" ? "Collections" : show === "series" ? "Series" : "Artifacts"
}

// The pending page for whatever route is loading, from its static data.
export function RouteSkeleton() {
  const { staticData, search, params } = useLeaf()
  const text = searchText
  const layout = useLayout(text(search, "view") === "grid" ? "grid" : undefined)
  const kind: SkeletonKind | undefined = staticData?.skeleton
  switch (kind) {
    case "library":
      return (
        <LibrarySkeleton
          title={libraryTitle(text(search, "show"))}
          layout={layout}
        />
      )
    case "media":
      return <MediaSkeleton />
    case "artifact":
      return <ArtifactSkeleton id={text(params, "id")} />
    case "media-item":
      return <MediaItemSkeleton />
    case "section":
      return <SectionSkeleton />
    default:
      return <FormSkeleton />
  }
}
