import { z } from "zod"
import { copyText } from "../../internal/ui/static/js/clipboard.js"

// One owner per mounted reader. No handlers, timers or message ports outlive it.
export function enhance(root: HTMLElement) {
  const controller = new AbortController()
  const { signal } = controller
  for (const pre of root.querySelectorAll("pre")) {
    const wrap = pre.parentElement?.classList.contains("code-block")
      ? pre.parentElement
      : document.createElement("div")
    if (wrap !== pre.parentElement) {
      wrap.className = "code-block"
      pre.replaceWith(wrap)
      wrap.append(pre)
    }
    const copy = document.createElement("button")
    copy.className = "code-copy"
    copy.type = "button"
    copy.textContent = "Copy"
    copy.setAttribute("aria-label", "Copy code")
    copy.setAttribute("aria-live", "polite")
    wrap.append(copy)
    let timer: number | undefined
    copy.addEventListener(
      "click",
      async () => {
        try {
          await copyText((pre.querySelector("code") ?? pre).innerText.replace(/\n$/, ""))
          copy.textContent = "Copied"
        } catch {
          copy.textContent = "Select and copy manually"
        }
        if (!signal.aborted) {
          clearTimeout(timer)
          timer = window.setTimeout(() => {
            copy.textContent = "Copy"
          }, 1800)
        }
      },
      { signal },
    )
    signal.addEventListener("abort", () => {
      clearTimeout(timer)
      copy.remove()
    })
  }
  for (const image of root.querySelectorAll<HTMLImageElement>("img:not(a img)")) {
    image.tabIndex = 0
    image.setAttribute("role", "button")
    image.addEventListener("click", () => zoom(image, signal), { signal })
    image.addEventListener(
      "keydown",
      (event) => {
        if (event.key === "Enter" || event.key === " ") {
          event.preventDefault()
          zoom(image, signal)
        }
      },
      { signal },
    )
  }
  for (const section of root.querySelectorAll<HTMLElement>("[data-post-component]"))
    sandbox(section, signal)
  return () => controller.abort()
}

function zoom(image: HTMLImageElement, signal: AbortSignal) {
  const dialog = document.createElement("dialog")
  dialog.className = "zoom"
  dialog.setAttribute("aria-label", image.alt || "Image")
  const close = document.createElement("button")
  close.type = "button"
  close.className = "btn zoom__close"
  close.textContent = "Close"
  const large = new Image()
  large.src = image.currentSrc || image.src
  large.alt = image.alt
  large.className = "zoom__img"
  large.referrerPolicy = "no-referrer"
  dialog.append(close, large)
  document.body.append(dialog)
  const remove = () => dialog.remove()
  signal.addEventListener("abort", remove, { once: true })
  dialog.addEventListener("click", () => dialog.close())
  dialog.addEventListener(
    "close",
    () => {
      signal.removeEventListener("abort", remove)
      remove()
    },
    { once: true },
  )
  dialog.showModal()
}

const payloadSchema = z.object({
  version: z.literal(1),
  title: z.string(),
  html: z.string(),
  css: z.string().optional(),
  js: z.string().optional(),
})
const reply = z.discriminatedUnion("type", [
  z.object({ type: z.literal("ready") }),
  z.object({ type: z.literal("error") }),
  z.object({ type: z.literal("resize"), width: z.number().positive(), height: z.number() }),
])

// Same opaque-origin runtime and message protocol as interactive.js.
function sandbox(section: HTMLElement, signal: AbortSignal) {
  const template = section.querySelector(".post-component__payload")
  const mount = section.querySelector(".post-component__mount")
  const fallback = section.querySelector(".post-component__fallback")
  const src = document.body.dataset.componentRuntime
  if (!(template instanceof HTMLTemplateElement) || !mount || !fallback || !src) return
  const runtime = URL.parse(src, location.href)
  if (!runtime || runtime.origin !== location.origin || runtime.pathname !== "/static/interactive.html")
    return
  let payload: z.infer<typeof payloadSchema>
  try {
    payload = payloadSchema.parse(JSON.parse(template.content.textContent ?? ""))
  } catch {
    return
  }
  const frame = document.createElement("iframe")
  frame.title = payload.title
  frame.className = "post-component__frame"
  frame.setAttribute("sandbox", "allow-scripts")
  frame.referrerPolicy = "no-referrer"
  frame.allow =
    "camera 'none'; microphone 'none'; geolocation 'none'; clipboard-read 'none'; clipboard-write 'none'"
  frame.style.visibility = "hidden"
  frame.src = runtime.href
  const explanation = document.createElement("details")
  explanation.className = "post-component__description"
  const summary = document.createElement("summary")
  summary.textContent = "Read explanation"
  fallback.replaceWith(explanation)
  explanation.append(summary, fallback)
  const { port1, port2 } = new MessageChannel()
  const reduced = matchMedia("(prefers-reduced-motion: reduce)")
  const environment = () => {
    const style = getComputedStyle(section)
    const tokens: Record<string, string> = {}
    for (const name of [
      "color-surface",
      "color-surface-2",
      "color-surface-3",
      "color-text",
      "color-text-2",
      "color-text-3",
      "color-accent",
      "color-border",
      "color-border-strong",
      "color-danger",
      "color-accent-solid",
      "color-accent-solid-hover",
      "color-accent-ink",
      "font-sans",
      "text-md",
      "text-sm",
      "text-meta",
      "leading-normal",
      "spacing-1",
      "spacing-2",
      "spacing-3",
      "spacing-4",
      "spacing-5",
      "spacing-6",
      "spacing-7",
      "spacing-8",
      "tap-min",
      "duration-base",
      "ease-out",
    ]) {
      tokens["--" + name] = style.getPropertyValue("--" + name).trim()
    }
    tokens["--font-mono"] = style.getPropertyValue("--font-artifact-mono")
    tokens["--control-h"] = style.getPropertyValue("--artifact-control-h")
    tokens["--leading-prose"] = style.getPropertyValue("--artifact-leading-prose")
    return {
      type: "environment",
      scheme: document.documentElement.dataset.scheme,
      reducedMotion: reduced.matches,
      tokens,
    }
  }
  const update = () => port1.postMessage(environment())
  const stop = () => {
    clearTimeout(timer)
    document.removeEventListener("arto:theme", update)
    reduced.removeEventListener("change", update)
    port1.close()
    frame.remove()
    explanation.replaceWith(fallback)
    signal.removeEventListener("abort", stop)
  }
  const timer = setTimeout(stop, 10000)
  signal.addEventListener("abort", stop, { once: true })
  document.addEventListener("arto:theme", update)
  reduced.addEventListener("change", update)
  port1.onmessage = (event: MessageEvent<unknown>) => {
    const message = reply.safeParse(event.data)
    if (!message.success) return
    const data = message.data
    if (data.type === "error") stop()
    if (data.type === "ready") {
      clearTimeout(timer)
      frame.style.visibility = "visible"
    }
    if (data.type === "resize" && Math.abs(data.width - frame.clientWidth) <= 2)
      frame.style.height = Math.max(160, Math.min(1200, Math.ceil(data.height))) + "px"
  }
  let loaded = false
  frame.addEventListener(
    "load",
    () => {
      if (loaded) {
        stop()
        return
      }
      loaded = true
      frame.contentWindow?.postMessage({ type: "arto:init", payload, environment: environment() }, "*", [
        port2,
      ])
    },
    { signal },
  )
  mount.append(frame)
}
