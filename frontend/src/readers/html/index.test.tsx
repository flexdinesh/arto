// @vitest-environment jsdom
import { StrictMode, useState } from "react"
import { afterEach, beforeEach, expect, it, vi } from "vitest"
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { HTMLReader } from "."

const props = {
  id: "example",
  title: "Switchboard",
  explanationHtml: "<p>Connect a cable.</p>",
  focus: false,
  about: false,
  onAboutChange: vi.fn(),
  copyUrl: "arto-dev://artifact/example",
}

const motion = Object.assign(new EventTarget(), { matches: false })
const port = { start: vi.fn(), close: vi.fn(), postMessage: vi.fn() }
const remote = {}

beforeEach(() => {
  vi.stubGlobal("isSecureContext", true)
  vi.stubGlobal("matchMedia", () => motion)
  vi.stubGlobal(
    "MessageChannel",
    class {
      port1 = port
      port2 = remote
    },
  )
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.clearAllMocks()
  motion.matches = false
  document.documentElement.removeAttribute("style")
  delete document.documentElement.dataset.scheme
})

function artifact() {
  const frame = screen.getByTitle(props.title)
  if (!(frame instanceof HTMLIFrameElement) || !frame.contentWindow) throw new Error("Missing frame")
  const child = frame.contentWindow
  const post = vi.spyOn(child, "postMessage").mockImplementation(() => {})
  function ready(origin = "null", source = child, type = "arto:artifact:ready") {
    window.dispatchEvent(new MessageEvent("message", { source, origin, data: { type } }))
  }
  return { frame, post, ready }
}

it("only loads a server-authorized artifact path in an opaque, restricted frame", () => {
  const view = render(<HTMLReader {...props} />)
  const { frame } = artifact()
  expect(frame.src).toBe(location.origin + "/_/artifacts/example")
  expect(frame.hasAttribute("srcdoc")).toBe(false)
  expect(frame.getAttribute("sandbox")).toBe("allow-scripts")
  expect(frame.getAttribute("referrerpolicy")).toBe("no-referrer")
  expect(frame.getAttribute("allow")).toBe(
    "camera 'none'; microphone 'none'; geolocation 'none'; clipboard-read 'none'; clipboard-write 'none'; payment 'none'; fullscreen 'none'",
  )
  for (const id of ["..", "../source/example", "%2e%2e", "x?other", "//other.test"]) {
    view.rerender(<HTMLReader {...props} id={id} />)
    expect(screen.queryByTitle(props.title)).toBeNull()
  }
})

it("accepts only this frame's opaque ready event and sends only the kit environment", async () => {
  const root = document.documentElement
  root.style.setProperty("--font-artifact-mono", "original")
  root.style.setProperty("--artifact-control-h", "compact")
  root.style.setProperty("--artifact-leading-prose", "relaxed")
  root.style.setProperty("--color-focus", "focus")
  root.style.setProperty("--color-private", "secret")
  const view = render(
    <StrictMode>
      <HTMLReader {...props} />
    </StrictMode>,
  )
  const { frame, post, ready } = artifact()
  fireEvent.load(frame)
  expect(post).toHaveBeenCalledWith({ type: "arto:artifact:hello" }, "*")
  post.mockClear()
  ready(location.origin)
  ready("null", window)
  ready("null", undefined, "arto:artifact:copy")
  expect(post).not.toHaveBeenCalled()
  ready()
  ready()
  expect(post).toHaveBeenCalledTimes(1)
  expect(post).toHaveBeenCalledWith(
    {
      type: "arto:artifact:init",
      environment: {
        type: "environment",
        scheme: "light",
        reducedMotion: false,
        tokens: expect.objectContaining({
          "--font-mono": "original",
          "--control-h": "compact",
          "--leading-prose": "relaxed",
          "--color-focus": "focus",
        }),
      },
    },
    "*",
    [remote],
  )
  expect(JSON.stringify(post.mock.calls)).not.toContain("secret")
  root.dataset.scheme = "dark"
  await waitFor(() =>
    expect(port.postMessage).toHaveBeenCalledWith(expect.objectContaining({ scheme: "dark" })),
  )
  motion.matches = true
  motion.dispatchEvent(new Event("change"))
  expect(port.postMessage).toHaveBeenLastCalledWith(expect.objectContaining({ reducedMotion: true }))
  port.postMessage.mockClear()
  document.dispatchEvent(new Event("arto:theme"))
  expect(port.postMessage).toHaveBeenCalledTimes(1)
  fireEvent.load(frame)
  ready()
  motion.dispatchEvent(new Event("change"))
  document.dispatchEvent(new Event("arto:theme"))
  expect(port.postMessage).toHaveBeenCalledTimes(1)
  expect(post).toHaveBeenCalledTimes(1)
  view.unmount()
  expect(port.close).toHaveBeenCalledTimes(1)
})

it("retires a navigated frame even when the original document never signaled ready", () => {
  render(<HTMLReader {...props} />)
  const { frame, ready, post } = artifact()
  fireEvent.load(frame)
  fireEvent.load(frame)
  ready()
  expect(post).toHaveBeenCalledTimes(1)
  expect(port.start).not.toHaveBeenCalled()
})

it("closes the channel on permanent page exit and ignores late messages", () => {
  const view = render(<HTMLReader {...props} />)
  const { ready } = artifact()
  ready()
  window.dispatchEvent(new PageTransitionEvent("pagehide", { persisted: true }))
  expect(port.close).not.toHaveBeenCalled()
  window.dispatchEvent(new PageTransitionEvent("pagehide"))
  ready()
  document.dispatchEvent(new Event("arto:theme"))
  expect(port.postMessage).not.toHaveBeenCalled()
  expect(port.start).toHaveBeenCalledTimes(1)
  view.unmount()
  expect(port.close).toHaveBeenCalledTimes(1)
})

it("preserves the running artifact through focus and About, and replaces it only on reload or ID change", async () => {
  const user = userEvent.setup()
  function Reader({ focus, id = props.id }: { focus: boolean; id?: string }) {
    const [about, setAbout] = useState(true)
    return <HTMLReader {...props} id={id} focus={focus} about={about} onAboutChange={setAbout} />
  }
  const view = render(<Reader focus={false} />)
  const first = artifact()
  first.ready()
  expect(screen.getByRole("complementary", { name: "About" }).textContent).toContain("Connect a cable.")
  await user.click(screen.getByRole("button", { name: "Close panel" }))
  expect(document.activeElement).toBe(screen.getByRole("button", { name: "About" }))
  view.rerender(<Reader focus />)
  const toggle = () => screen.getByRole("button", { name: "Arto artifact options" })
  await user.click(toggle())
  await user.click(screen.getByRole("button", { name: "Read explanation" }))
  expect(document.activeElement).toBe(screen.getByRole("complementary", { name: "Explanation" }))
  await user.keyboard("{Escape}")
  expect(document.activeElement).toBe(toggle())
  expect(screen.queryByText("Connect a cable.")).toBeNull()
  expect(screen.getByTitle(props.title)).toBe(first.frame)
  expect(port.close).not.toHaveBeenCalled()
  await user.click(toggle())
  await user.click(screen.getByRole("button", { name: "Reload" }))
  const second = artifact()
  expect(second.frame).not.toBe(first.frame)
  expect(port.close).toHaveBeenCalledTimes(1)
  second.ready()
  view.rerender(<Reader focus id="next" />)
  expect(port.close).toHaveBeenCalledTimes(2)
  const third = artifact()
  expect(third.frame.src).toBe(location.origin + "/_/artifacts/next")
  third.ready()
  view.unmount()
  expect(port.close).toHaveBeenCalledTimes(3)
})

it("copies the supplied link in the parent and closes the menu before exiting focus", async () => {
  const user = userEvent.setup()
  vi.stubGlobal("isSecureContext", true)
  render(<HTMLReader {...props} focus />)
  const toggle = screen.getByRole("button", { name: "Arto artifact options" })
  await user.click(toggle)
  await user.click(screen.getByRole("button", { name: "Copy link" }))
  expect(await navigator.clipboard.readText()).toBe(props.copyUrl)
  expect(screen.getByRole("status").textContent).toBe("Link copied.")
  await user.keyboard("{Escape}")
  expect(document.activeElement).toBe(toggle)
  expect(toggle.getAttribute("aria-expanded")).toBe("false")
})
