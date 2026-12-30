// Keep this allowlist in sync with artifact-frame.js. No user or navigation data
// crosses the sandbox boundary, even when the document opts into the kit.
const tokenNames = [
  "--color-surface",
  "--color-surface-2",
  "--color-surface-3",
  "--color-text",
  "--color-text-2",
  "--color-text-3",
  "--color-accent",
  "--color-border",
  "--color-border-strong",
  "--color-danger",
  "--color-focus",
  "--color-accent-solid",
  "--color-accent-solid-hover",
  "--color-accent-ink",
  "--font-sans",
  "--text-md",
  "--text-sm",
  "--text-meta",
  "--leading-normal",
  "--spacing-1",
  "--spacing-2",
  "--spacing-3",
  "--spacing-4",
  "--spacing-5",
  "--spacing-6",
  "--spacing-7",
  "--spacing-8",
  "--tap-min",
  "--duration-base",
  "--ease-out",
]

function environment(reducedMotion: boolean) {
  const root = document.documentElement
  const style = getComputedStyle(root)
  function read(name: string) {
    return style.getPropertyValue(name).trim()
  }
  // Published artifacts retain their original typography and control sizes.
  const tokens: Record<string, string> = {
    "--font-mono": read("--font-artifact-mono"),
    "--control-h": read("--artifact-control-h"),
    "--leading-prose": read("--artifact-leading-prose"),
  }
  for (const name of tokenNames) tokens[name] = read(name)
  return {
    type: "environment",
    scheme: root.dataset.scheme === "dark" ? "dark" : "light",
    reducedMotion,
    tokens,
  }
}

// Stable React ref. Only an explicit reload or a new artifact gets a new frame.
export function connectFrame(frame: HTMLIFrameElement | null) {
  if (!frame) return
  const controller = new AbortController()
  const { signal } = controller
  const motion = matchMedia("(prefers-reduced-motion: reduce)")
  let port: MessagePort | undefined
  let loaded = false

  function update() {
    port?.postMessage(environment(motion.matches))
  }
  const observer = new MutationObserver(update)
  function dispose() {
    if (signal.aborted) return
    controller.abort()
    observer.disconnect()
    port?.close()
  }

  function ready(event: MessageEvent<unknown>) {
    const child = frame?.contentWindow
    const data = event.data
    if (
      !child ||
      event.source !== child ||
      event.origin !== "null" ||
      typeof data !== "object" ||
      data === null ||
      !("type" in data) ||
      data.type !== "arto:artifact:ready"
    )
      return
    window.removeEventListener("message", ready)
    const channel = new MessageChannel()
    port = channel.port1
    frame.setAttribute("data-ready", "")
    // An opaque origin requires "*". The port never accepts app commands.
    port.start()
    child.postMessage({ type: "arto:artifact:init", environment: environment(motion.matches) }, "*", [
      channel.port2,
    ])
    observer.observe(document.documentElement, { attributes: true, attributeFilter: ["data-scheme"] })
    document.addEventListener("arto:theme", update, { signal })
    motion.addEventListener("change", update, { signal })
  }
  const hello = () => frame.contentWindow?.postMessage({ type: "arto:artifact:hello" }, "*")
  window.addEventListener("message", ready, { signal })
  frame.addEventListener(
    "load",
    () => {
      // A WindowProxy can survive navigation. Never reconnect to another document.
      if (loaded) return dispose()
      loaded = true
      frame.setAttribute("data-ready", "")
      hello()
    },
    { signal },
  )
  window.addEventListener(
    "pagehide",
    (event) => {
      if (!event.persisted) dispose()
    },
    { signal },
  )
  hello()
  return dispose
}
