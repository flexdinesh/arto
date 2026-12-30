import { useId, useLayoutEffect, useRef, useState } from "react"
import { Icon } from "@/components/icons"
import { Button } from "@/components/ui/button"
import { useViewport } from "./viewport"
import type { ImageInfo } from "./schema"

export { imageInfo, type ImageInfo } from "./schema"

type Props = { image: ImageInfo; focus: boolean; media?: boolean }
type State = "loading" | "ready" | "error"

export function ImageReader(props: Props) {
  return <Viewer key={props.image.path} {...props} />
}

function Viewer({ image, focus, media }: Props) {
  const help = useId()
  const [preview, setPreview] = useState<State>("loading")
  const [detail, setDetail] = useState<State>("loading")
  const [motion, setMotion] = useState<State | "off">("off")
  const [checker, setChecker] = useState(false)
  const viewport = useViewport(image, focus)
  const { view, dragging, pannable, stage, handlers } = viewport
  const ready = preview === "ready"
  const playing = motion === "loading" || motion === "ready"
  const needDetail = !media && ready && (view.mode === "actual" || view.scale > view.fitted)
  const showDetail = detail === "ready" && view.mode !== "fit"
  const failed = preview === "error"

  useLayoutEffect(() => {
    if (!playing) return
    const controller = new AbortController()
    const { signal } = controller
    const stop = () => setMotion("off")
    const preference = matchMedia("(prefers-reduced-motion: reduce)")
    preference.addEventListener(
      "change",
      (event) => {
        if (event.matches) stop()
      },
      { signal },
    )
    document.addEventListener(
      "visibilitychange",
      () => {
        if (document.hidden) stop()
      },
      { signal },
    )
    window.addEventListener("pagehide", stop, { signal })
    return () => controller.abort()
  }, [playing])

  const status =
    motion === "loading"
      ? "Loading animation…"
      : motion === "error"
        ? "Animation unavailable. Reload to try again."
        : needDetail && detail === "error" && !playing
          ? "Full-resolution preview unavailable. Reload to try again."
          : ""

  return (
    <section
      className={media ? "viewer__image image-file" : "panel image-file"}
      aria-label="Image viewer"
      data-image-viewer=""
    >
      <div className="image-file__header">
        <div
          className="image-file__tools"
          role="group"
          aria-label="Image controls"
          data-image-controls=""
          inert={!ready}
          hidden={failed}
        >
          <Zoom viewport={viewport} />
          <div className="image-file__options">
            <Button
              variant="quiet"
              className="btn--sm"
              data-image-action="checker"
              aria-pressed={checker}
              onClick={() => setChecker(!checker)}
            >
              Checkerboard
            </Button>
            {image.animated && (
              <Button
                variant="quiet"
                className="btn--sm"
                data-image-action="play"
                onClick={() => setMotion(playing ? "off" : "loading")}
              >
                {playing ? "Stop" : "Play"}
              </Button>
            )}
          </div>
          <div
            className="image-file__pan"
            role="group"
            aria-label="Pan image"
            data-image-pan=""
            hidden={!pannable}
          >
            {viewport.directions.map(({ name, disabled, dx, dy }) => (
              <Button
                key={name}
                variant="icon"
                className={name === "up" ? "image-file__pan-up" : undefined}
                data-image-action={name}
                title={"Pan " + name}
                aria-label={"Pan " + name}
                aria-disabled={disabled}
                onClick={() =>
                  viewport.pan(dx * view.stage.width * 0.75, dy * view.stage.height * 0.75)
                }
              >
                <Icon name={name === "up" ? "arrow-down" : "arrow-" + name} />
              </Button>
            ))}
          </div>
        </div>
      </div>
      <div
        className="image-file__stage"
        data-image-stage=""
        data-image-pannable={pannable ? "" : undefined}
        data-image-dragging={dragging ? "" : undefined}
        ref={stage}
        {...(ready && handlers)}
        tabIndex={ready ? 0 : undefined}
        role={ready ? "region" : undefined}
        aria-label={ready ? "Image canvas" : undefined}
        aria-describedby={ready ? help : undefined}
        aria-keyshortcuts={ready ? "0 1 + - ArrowLeft ArrowRight ArrowUp ArrowDown" : undefined}
      >
        <div
          className="image-file__canvas"
          data-image-canvas=""
          hidden={failed}
          data-image-positioned={ready ? "" : undefined}
          data-image-checker={checker ? "" : undefined}
          style={
            ready
              ? {
                  width: view.width,
                  height: view.height,
                  transform: `translate(${view.x}px, ${view.y}px)`,
                }
              : undefined
          }
        >
          <Variant
            image={image}
            variant={media ? "media" : "preview"}
            visible={!showDetail && motion !== "ready"}
            onState={setPreview}
          />
          {(needDetail || detail === "ready") && (
            <Variant
              image={image}
              variant="detail"
              visible={showDetail && motion !== "ready"}
              onState={setDetail}
            />
          )}
          {playing && (
            <Variant
              image={image}
              variant="animation"
              visible={motion === "ready"}
              onState={setMotion}
            />
          )}
        </div>
        <p className="image-file__error" data-image-error="" hidden={!failed} role="alert">
          Image preview unavailable. Reload to try again.
        </p>
      </div>
      <p className="visually-hidden" id={help}>
        Use plus and minus to zoom, 0 to fit, and 1 for actual size. When the image extends beyond
        the canvas, use the arrow keys or pan buttons to move around it.
      </p>
      <p className="image-file__status" data-image-status="" role="status">
        {status}
      </p>
    </section>
  )
}

function Zoom({ viewport }: { viewport: ReturnType<typeof useViewport> }) {
  const { view, reset, zoom, atMin, atMax } = viewport
  return (
    <div className="image-file__zoom" role="group" aria-label="Zoom">
      <Button
        variant="quiet"
        className="btn--sm"
        data-image-action="fit"
        aria-pressed={view.mode === "fit"}
        title="Fit and reset (0)"
        onClick={() => reset("fit")}
      >
        Fit
      </Button>
      <Button
        variant="quiet"
        className="btn--sm"
        data-image-action="actual"
        aria-pressed={view.mode === "actual"}
        title="Actual size (1)"
        onClick={() => reset("actual")}
      >
        Actual size
      </Button>
      <Button
        variant="quiet"
        className="btn--sm"
        data-image-action="out"
        aria-label="Zoom out"
        title="Zoom out (−)"
        disabled={atMin}
        onClick={() => zoom(1 / 1.25)}
      >
        −
      </Button>
      <output className="image-file__scale" aria-label="Zoom level" data-image-scale="">
        {Math.round(view.scale * 1000) / 10}%
      </output>
      <Button
        variant="quiet"
        className="btn--sm"
        data-image-action="in"
        aria-label="Zoom in"
        title="Zoom in (+)"
        disabled={atMax}
        onClick={() => zoom(1.25)}
      >
        +
      </Button>
    </div>
  )
}

// Keep the still visible until the requested variant is ready. Removing src
// also stops an animated image if the reader is replaced during playback.
function Variant({
  image,
  variant,
  visible,
  onState,
}: {
  image: ImageInfo
  variant: "preview" | "detail" | "animation" | "media"
  visible: boolean
  onState: (value: State) => void
}) {
  const ref = useRef<HTMLImageElement>(null)
  const src = variant === "media" ? image.path : image.path + "/" + variant
  useLayoutEffect(() => {
    const node = ref.current
    if (!node) return
    let active = true
    function loaded() {
      if (active) onState("ready")
    }
    function failed() {
      if (active) onState("error")
    }
    onState("loading")
    node.onload = loaded
    node.onerror = failed
    // React may reattach layout effects to the same DOM after a cleanup.
    if (!node.hasAttribute("src")) node.src = src
    if (variant === "detail" && node.decode) {
      node.onload = null
      void node.decode().then(loaded, failed)
    }
    return () => {
      active = false
      node.onload = node.onerror = null
      node.removeAttribute("src")
    }
  }, [src, variant, onState])
  const img = (
    <img
      ref={ref}
      src={src}
      alt={image.alt || image.name}
      width={image.width}
      height={image.height}
      data-image-poster={variant === "preview" || variant === "media" ? "" : undefined}
      draggable={false}
      decoding="async"
      style={visible ? undefined : { display: "none" }}
    />
  )
  if (variant !== "media" || !src.endsWith(".svg")) return img
  return (
    <picture>
      <source media="(prefers-reduced-motion: reduce)" srcSet={src + "?motion=reduce"} />
      {img}
    </picture>
  )
}
