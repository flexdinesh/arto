import { useEffect, useEffectEvent, useLayoutEffect, useRef, useState } from "react"
import { Link, useRouter } from "@tanstack/react-router"
import { RequestError, useRead, useSession, type Session } from "@/api/client"
import { imageQuery } from "@/api/pages"
import { Load, usableKey } from "@/components/common"
import { Icon } from "@/components/icons"
import { MediaItemSkeleton } from "@/components/skeletons"
import { Button } from "@/components/ui/button"
import { ImageReader } from "@/readers/image"
import { useMedia, MOBILE_QUERY } from "@/lib/responsive"
import { Sheet, SheetContent } from "@/components/ui/sheet"
import { Details } from "./details"
import { MediaHeader } from "./header"
import { overlay } from "./navigation"
import { imageID } from "./schema"

type Props = { session: Session; id: string }

export function MediaViewPage({ slug, id }: { slug?: string; id: string }) {
  const query = useSession(slug)
  return (
    <Load query={query} fallback={<MediaItemSkeleton />}>
      {(session) => (
        <main id="main" className="shell-page">
          <MediaHeader
            standalone
          />
          <Viewer session={session} id={id} />
        </main>
      )}
    </Load>
  )
}

export function MediaDialog({ session, id }: Props) {
  const dialog = useRef<HTMLDialogElement>(null)
  const opener = useRef<HTMLElement | null>(null)
  const router = useRouter()
  const close = () => router.history.back()
  useLayoutEffect(() => {
    const node = dialog.current
    if (!node) return
    node.showModal()
    return () => {
      node.close()
      const link = opener.current
      if (link?.isConnected) {
        link.focus({ preventScroll: true })
        link.scrollIntoView({ block: "nearest" })
      }
    }
  }, [])
  useLayoutEffect(() => {
    const link = document.getElementById("media-" + id)
    if (link) opener.current = link
    const node = dialog.current
    if (node) {
      node.scrollTop = 0
      if (document.activeElement === document.body || !node.contains(document.activeElement))
        node.focus({ preventScroll: true })
    }
  }, [id])
  return (
    <dialog
      ref={dialog}
      className="viewer-dialog"
      tabIndex={-1}
      aria-label="Image viewer"
      onCancel={(event) => {
        if (event.target !== event.currentTarget) return
        event.preventDefault()
        close()
      }}
      onClick={(event) => {
        if (event.target === event.currentTarget) close()
      }}
    >
      <Viewer session={session} id={id} modal />
    </dialog>
  )
}

function Viewer({ session, id, modal = false }: Props & { modal?: boolean }) {
  const router = useRouter()
  const mobile = useMedia(MOBILE_QUERY)
  const [detailsOpen, setDetailsOpen] = useState(false)
  const valid = imageID.safeParse(id).success
  const query = useRead(imageQuery(session, id), valid)
  const data = valid && query.data?.image.id === id ? query.data : undefined
  const missing = !valid || (query.error instanceof RequestError && query.error.status === 404)
  const base = session.home + "media"
  const viewer = useRef<HTMLElement>(null)

  function close() {
    if (modal) router.history.back()
    else
      void router.navigate({
        to: base,
        replace: true,
        search: { offset: data?.offset ? String(data.offset) : undefined },
        state: { artoTile: id },
      })
  }
  function step(next: string) {
    return modal ? overlay(session.home, next) : { to: base + "/" + next + "/view" }
  }
  const shortcut = useEffectEvent((event: KeyboardEvent) => {
    if (
      !usableKey(event) ||
      event.metaKey ||
      event.ctrlKey ||
      event.altKey ||
      !(event.target instanceof Element) ||
      document.querySelector("dialog[open]:not(.viewer-dialog), :popover-open, [data-popup-open]")
    )
      return
    if (!modal && event.key === "Escape") {
      event.preventDefault()
      close()
      return
    }
    if (!event.key.startsWith("Arrow") || !data) return
    // Zoomed canvases own arrows even at a pan boundary.
    const stage = viewer.current?.querySelector("[data-image-pannable]")
    if (stage) {
      if (stage.contains(event.target) || event.target.closest(".viewer__details")) return
      if (
        !stage.dispatchEvent(
          new KeyboardEvent("keydown", {
            key: event.key,
            shiftKey: event.shiftKey,
            bubbles: true,
            cancelable: true,
          }),
        )
      )
        event.preventDefault()
      return
    }
    const next =
      event.key === "ArrowLeft" ? data.newer : event.key === "ArrowRight" ? data.older : ""
    if (!next || event.shiftKey) return
    event.preventDefault()
    void router.navigate({ ...step(next), replace: true })
  })
  useEffect(() => {
    const handle = (event: KeyboardEvent) => shortcut(event)
    document.addEventListener("keydown", handle)
    return () => document.removeEventListener("keydown", handle)
  }, [])
  useLayoutEffect(() => {
    if (!modal) window.scrollTo(0, 0)
  }, [modal, id])
  function arrow(newer: boolean) {
    const next = newer ? data?.newer : data?.older
    const label = newer ? "Newer image" : "Older image"
    const icon = <Icon name={newer ? "arrow-left" : "arrow-right"} />
    return next ? (
      <Link
        className="icon-btn"
        aria-label={label}
        aria-keyshortcuts={newer ? "ArrowLeft" : "ArrowRight"}
        title={label + (newer ? " (Left arrow)" : " (Right arrow)")}
        {...step(next)}
        replace
      >
        {icon}
      </Link>
    ) : (
      <span className="icon-btn viewer__end" aria-hidden="true">
        {icon}
      </span>
    )
  }
  const image = data?.image
  return (
    <section className="viewer" ref={viewer} aria-label="Media">
      <title>{(image?.title ?? "Media") + " · Arto"}</title>
      <header className="viewer__bar">
        <div className="viewer__lead">
          <Button
            variant="icon"
            aria-label="Close"
            aria-keyshortcuts="Escape"
            title="Back to Media (Escape)"
            onClick={close}
          >
            <Icon name="x" />
          </Button>
          {data && (
            <span className="viewer__place" role="status">
              <span className="visually-hidden">{data.image.title}, </span>
              {data.position.toLocaleString()} of {data.total.toLocaleString()}
            </span>
          )}
        </div>
        <div className="viewer__actions">
          {image && (
            <a
              className="btn viewer__open"
              href={image.path}
              target="_blank"
              rel="noopener"
              aria-label="Open in new tab"
              title="Open in new tab"
            >
              <Icon name="maximize-2" small />
              <span className="viewer__open-label">Open in new tab</span>
            </a>
          )}
          <nav className="viewer__nav" aria-label="Images">
            {arrow(true)}
            {arrow(false)}
          </nav>
          <Button
            variant="icon"
            className="viewer__details-toggle"
            aria-label="Details"
            title="Details"
            aria-haspopup="dialog"
            onClick={() => setDetailsOpen(true)}
          >
            <Icon name="panel-right" />
          </Button>
        </div>
      </header>
      {data && image ? (
        <div className="viewer__body" key={image.id}>
          <ImageReader
            image={{ ...image, name: image.title, animated: false }}
            focus={false}
            media
          />
          <Details data={data} base={base} />
          {mobile && (
            <Sheet open={detailsOpen} onOpenChange={setDetailsOpen}>
              <SheetContent
                title="Details"
                about={image.title}
                container={viewer.current?.closest("dialog") ?? null}
              >
                <div className="viewer__details-sheet">
                  <Details data={data} base={base} />
                </div>
              </SheetContent>
            </Sheet>
          )}
        </div>
      ) : missing || query.isError || query.data ? (
        <div className="empty empty--error" role="alert">
          <h1 className="empty__title">
            {missing ? "Image not found" : "Couldn’t load this image"}
          </h1>
          {!missing && <Button onClick={() => void query.refetch()}>Try again</Button>}
        </div>
      ) : (
        <div className="empty" role="status">
          Loading image…
        </div>
      )}
    </section>
  )
}
