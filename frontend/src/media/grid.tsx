import { lazy, Suspense, useEffect, useLayoutEffect, useRef, useState, type MouseEvent } from "react"
import { useInfiniteQuery } from "@tanstack/react-query"
import { Link, useLocation, useRouter } from "@tanstack/react-router"
import { useSession, type Session } from "@/api/client"
import { mediaQuery } from "@/api/pages"
import { Age, Failure, Load } from "@/components/common"
import { MediaSkeleton } from "@/components/skeletons"
import { Button } from "@/components/ui/button"
import { MediaHeader } from "./header"
import { overlay } from "./navigation"
import type { MediaImage } from "./schema"

const MediaDialog = lazy(async () => ({ default: (await import("./viewer")).MediaDialog }))

export function MediaPage({ slug, offset }: { slug?: string; offset?: string }) {
  const session = useSession(slug)
  return (
    <Load query={session} fallback={<MediaSkeleton />}>
      {(s) => (
        <Grid
          key={s.userId + "/" + s.teamId + "/" + offset}
          session={s}
          start={Number(offset ?? 0)}
        />
      )}
    </Load>
  )
}

function Grid({ session, start }: { session: Session; start: number }) {
  const { home } = session
  const selected = useLocation({
    select: (location) => location.maskedLocation && location.state.artoMedia,
  })
  const tile = useLocation({ select: (location) => location.state.artoTile })
  const restored = useRef(false)
  const grid = useRef<HTMLUListElement>(null)
  const router = useRouter()
  const more = useRef<HTMLDivElement>(null)
  const query = useInfiniteQuery(mediaQuery(session, start))
  const { hasNextPage, fetchNextPage, isFetching, isFetchNextPageError } = query
  const first = query.data?.pages[0]
  useEffect(() => {
    const node = more.current
    if (
      !node ||
      selected ||
      !hasNextPage ||
      isFetching ||
      isFetchNextPageError ||
      !("IntersectionObserver" in window)
    )
      return
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) void fetchNextPage()
      },
      { rootMargin: "100% 0px" },
    )
    observer.observe(node)
    return () => observer.disconnect()
  }, [selected, fetchNextPage, hasNextPage, isFetching, isFetchNextPageError])
  // The address follows the visible page. The original offset stays in
  // the route while mounted, so replacing the URL never drops loaded rows.
  const pages = query.data?.pages
  useEffect(() => {
    if (selected || !pages || pages.length < 2) return
    let timer: number | undefined
    const align = () => {
      const list = grid.current
      if (!list || router.state.location.state.artoMedia) return
      const header =
        list.closest("main")?.querySelector(".mobile-bar") ??
        list.closest("main")?.querySelector(".media__heading")
      const top = header?.getBoundingClientRect().bottom ?? 0
      const row = Array.from(list.children).find(
        (item) => item.getBoundingClientRect().bottom > top,
      )
      if (!(row instanceof HTMLElement)) return
      const offset = Number(row.dataset.offset)
      if (
        !Number.isSafeInteger(offset) ||
        offset === (router.state.location.state.artoMediaOffset ?? start)
      )
        return
      void router.navigate({
        to: home + "media",
        search: true,
        replace: true,
        resetScroll: false,
        state: { artoMediaOffset: offset },
        mask: {
          to: home + "media",
          search: { offset: offset ? String(offset) : undefined },
          unmaskOnReload: true,
        },
      })
    }
    const scroll = () => {
      clearTimeout(timer)
      timer = window.setTimeout(align, 150)
    }
    window.addEventListener("scroll", scroll)
    return () => {
      window.removeEventListener("scroll", scroll)
      clearTimeout(timer)
    }
  }, [home, pages, router, selected, start])
  useLayoutEffect(() => {
    if (!first || restored.current) return
    restored.current = true
    if (tile && !selected) document.getElementById("media-" + tile)?.focus()
    else window.scrollTo(0, 0)
  }, [first, tile, selected])

  if (query.isError && !isFetchNextPageError)
    return <Failure error={query.error} retry={query.refetch} />
  if (!first || !query.data) return <MediaSkeleton />
  const ids = new Set<string>()
  const previous = first.offset - first.limit
  return (
    <main id="main" className="shell-page">
      {!selected && <title>Media · Arto</title>}
      <MediaHeader
        total={first.total}
      />
      {!first.items.length ? (
        <div className="empty empty--compact">
          <h2 className="empty__title">{first.total ? "Past the last page" : "No images yet"}</h2>
          {first.total ? (
            <p className="empty__actions">
              <Link className="btn" to={home + "media"}>
                First page
              </Link>
            </p>
          ) : (
            <p className="empty__text">
              {session.local
                ? "Images uploaded by your agents appear here."
                : "Agents upload images over MCP. They appear here by file name."}
            </p>
          )}
        </div>
      ) : (
        <section aria-label="Image results" aria-busy={isFetching}>
          {first.offset > 0 && (
            <div className="pages-earlier">
              <Link
                className="btn"
                rel="prev"
                to={home + "media"}
                search={{ offset: previous > 0 ? String(previous) : undefined }}
              >
                Show earlier images
              </Link>
            </div>
          )}
          <ul ref={grid} className="media-grid" role="list" aria-label="Images">
            {query.data.pages.flatMap((page) =>
              page.items.map((img) => {
                if (ids.has(img.id)) return null
                ids.add(img.id)
                return <Tile key={img.id} img={img} home={home} offset={page.offset} />
              }),
            )}
          </ul>
          {hasNextPage && (
            <div ref={more} className="pages-end">
              {isFetchNextPageError && <p role="alert">Couldn’t load more images.</p>}
              <Button disabled={isFetching} onClick={() => void fetchNextPage()}>
                {isFetchNextPageError ? "Try again" : isFetching ? "Loading…" : "Next"}
              </Button>
            </div>
          )}
          {!hasNextPage && first.items.length > 0 && (
            <div className="pages-end pages-end--done">
              <span>
                That’s all {first.total.toLocaleString()} {first.total === 1 ? "image" : "images"}
              </span>
              <Button variant="quiet" onClick={() => window.scrollTo({ top: 0 })}>
                Back to top
              </Button>
            </div>
          )}
        </section>
      )}
      {selected && (
        <Suspense fallback={<p role="status">Loading image…</p>}>
          <MediaDialog session={session} id={selected} />
        </Suspense>
      )}
    </main>
  )
}

function Tile({ img, home, offset }: { img: MediaImage; home: string; offset: number }) {
  const [ready, setReady] = useState<"ready" | "failed">()
  const router = useRouter()
  function open(event: MouseEvent<HTMLAnchorElement>) {
    if (
      event.defaultPrevented ||
      event.button !== 0 ||
      event.metaKey ||
      event.ctrlKey ||
      event.shiftKey ||
      event.altKey
    )
      return
    event.preventDefault()
    void router.navigate(overlay(home, img.id))
  }
  return (
    <li className="media-item" data-item={img.id} data-offset={offset}>
      <div
        className="media-item__thumb"
        data-image-ready={ready === "ready" ? "" : undefined}
        data-image-failed={ready === "failed" ? "" : undefined}
      >
        <picture>
          {img.ext === "svg" && (
            <source media="(prefers-reduced-motion: reduce)" srcSet={img.path + "?motion=reduce"} />
          )}
          <img
            src={img.path}
            alt={img.alt}
            width={img.width}
            height={img.height}
            loading="lazy"
            decoding="async"
            onLoad={() => setReady("ready")}
            onError={() => setReady("failed")}
          />
        </picture>
      </div>
      <a
        className="media-item__title"
        id={"media-" + img.id}
        href={home + "media/" + img.id + "/view"}
        onClick={open}
      >
        <bdi>{img.title}</bdi>
      </a>
      <p className="media-item__facts">
        <span>{img.ext.toUpperCase()}</span>
        <span>
          <span className="visually-hidden">Added </span>
          <Age date={img.createdAt} />
        </span>
      </p>
    </li>
  )
}
