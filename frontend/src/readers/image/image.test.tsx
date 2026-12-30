// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest"
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react"
import { ImageReader, imageInfo, type ImageInfo } from "./index"

const image: ImageInfo = {
  name: "waves.gif",
  alt: "Blue waves breaking on the beach",
  path: "/_/images/beach/2",
  width: 960,
  height: 480,
  animated: true,
}
const button = (name: string) => screen.getByRole("button", { name })
const shown = () => screen.getByRole("img").getAttribute("src")
const scale = () => screen.getByLabelText("Zoom level").textContent
function variant(name: string) {
  const node = document.querySelector(`img[src="${image.path}/${name}"]`)
  if (!(node instanceof HTMLImageElement)) throw new Error("Missing " + name)
  return node
}
function openImage() {
  const result = render(<ImageReader image={image} focus={false} />, { reactStrictMode: true })
  const poster = screen.getByRole("img", { name: image.alt })
  fireEvent.load(poster)
  return { ...result, stage: screen.getByRole("region", { name: "Image canvas" }) }
}

let preference: EventTarget
const disconnect = vi.fn()
beforeEach(() => {
  vi.spyOn(Element.prototype, "clientWidth", "get").mockReturnValue(480)
  vi.spyOn(Element.prototype, "clientHeight", "get").mockReturnValue(300)
  preference = Object.assign(new EventTarget(), { matches: true })
  vi.stubGlobal("matchMedia", () => preference)
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect = disconnect
    },
  )
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  disconnect.mockClear()
})

it("only accepts versioned image paths and positive dimensions", () => {
  expect(imageInfo.parse(image)).toEqual(image)
  for (const path of [
    "//other/preview",
    "/_/images/../2",
    image.path + "/original",
    "/_/images/beach/0",
  ]) {
    expect(imageInfo.safeParse({ ...image, path }).success).toBe(false)
  }
  expect(imageInfo.safeParse({ ...image, width: 0 }).success).toBe(false)
})

it("fits without trapping navigation, loads detail on demand, and clamps panning at edges", () => {
  const { stage } = openImage()
  expect(shown()).toBe(image.path + "/preview")
  expect(document.images.length).toBe(1)
  expect(scale()).toBe("50%")
  expect(fireEvent.keyDown(stage, { key: "ArrowRight" })).toBe(true)
  fireEvent.keyDown(stage, { key: "1" })
  expect(scale()).toBe("100%")
  expect(shown()).toBe(image.path + "/preview")
  fireEvent.load(variant("detail"))
  expect(shown()).toBe(image.path + "/detail")
  expect(fireEvent.keyDown(stage, { key: "ArrowRight" })).toBe(false)
  fireEvent.click(button("Pan right"))
  expect(button("Pan right").getAttribute("aria-disabled")).toBe("true")
  expect(fireEvent.keyDown(stage, { key: "ArrowRight" })).toBe(true)
  fireEvent.click(button("Checkerboard"))
  expect(button("Checkerboard").getAttribute("aria-pressed")).toBe("true")
  fireEvent.keyDown(stage, { key: "+" })
  expect(scale()).toBe("125%")
  fireEvent.keyDown(stage, { key: "0" })
  expect(shown()).toBe(image.path + "/preview")
  expect(screen.queryByRole("group", { name: "Pan image" })).toBeNull()
  vi.spyOn(stage, "clientWidth", "get").mockReturnValue(481)
  fireEvent.resize(window)
  expect(scale()).toBe("50.1%")
  expect(fireEvent.keyDown(stage, { key: "ArrowLeft" })).toBe(true)
})

it("keeps a small static image at actual size with filename fallback, and disables a blocked preview", () => {
  const small = { ...image, animated: false, alt: "", width: 12, height: 16 }
  const { rerender } = render(<ImageReader image={small} focus />)
  fireEvent.load(screen.getByRole("img", { name: image.name }))
  expect(scale()).toBe("100%")
  expect(screen.queryByRole("button", { name: "Play" })).toBeNull()
  rerender(<ImageReader image={{ ...image, path: "/_/images/blocked/1" }} focus />)
  fireEvent.error(screen.getByRole("img"))
  expect(screen.getByRole("alert").textContent).toContain("unavailable")
  expect(screen.queryByRole("img")).toBeNull()
  expect(screen.queryByRole("group", { name: "Image controls" })).toBeNull()
})

it("discards a pending decode when a different version opens", async () => {
  const { rerender } = openImage()
  let finish = () => {}
  const pending = new Promise<void>((resolve) => {
    finish = resolve
  })
  const prototype = HTMLImageElement.prototype
  const original = Object.getOwnPropertyDescriptor(prototype, "decode")
  Object.defineProperty(prototype, "decode", { configurable: true, value: () => pending })
  try {
    fireEvent.click(button("Actual size"))
    const old = variant("detail")
    expect(shown()).toBe(image.path + "/preview")
    const next = { ...image, path: "/_/images/beach/3" }
    rerender(<ImageReader image={next} focus={false} />)
    expect(old.hasAttribute("src")).toBe(false)
    fireEvent.load(screen.getByRole("img"))
    await act(async () => {
      finish()
      await pending
    })
    expect(shown()).toBe(next.path + "/preview")
    expect(scale()).toBe("50%")
  } finally {
    if (original) Object.defineProperty(prototype, "decode", original)
    else Reflect.deleteProperty(prototype, "decode")
  }
})

it("retains the still and announces unavailable detail and playback", () => {
  openImage()
  fireEvent.click(button("Actual size"))
  fireEvent.error(variant("detail"))
  expect(screen.getByText(/Full-resolution preview unavailable/)).toBeTruthy()
  fireEvent.click(button("Play"))
  fireEvent.error(variant("animation"))
  expect(screen.getByText(/Animation unavailable/)).toBeTruthy()
  expect(shown()).toBe(image.path + "/preview")
  expect(button("Play")).toBeTruthy()
})

it("requires explicit motion, stops on preference and visibility changes, and cancels pending requests", () => {
  const { unmount } = openImage()
  fireEvent.click(button("Play"))
  fireEvent.load(variant("animation"))
  expect(shown()).toBe(image.path + "/animation")
  act(() => {
    preference.dispatchEvent(Object.assign(new Event("change"), { matches: true }))
  })
  expect(shown()).toBe(image.path + "/preview")
  fireEvent.click(button("Play"))
  const pending = variant("animation")
  vi.spyOn(document, "hidden", "get").mockReturnValue(true)
  fireEvent(document, new Event("visibilitychange"))
  expect(pending.hasAttribute("src")).toBe(false)
  fireEvent.load(pending)
  expect(shown()).toBe(image.path + "/preview")
  fireEvent.click(button("Play"))
  fireEvent(window, new Event("pagehide"))
  fireEvent.click(button("Play"))
  fireEvent.click(button("Stop"))
  expect(shown()).toBe(image.path + "/preview")
  fireEvent.click(button("Play"))
  const last = variant("animation")
  unmount()
  expect(last.hasAttribute("src")).toBe(false)
  expect(disconnect).toHaveBeenCalled()
})

it("pinches around the midpoint, resumes drag with one pointer, and cancels interrupted gestures", () => {
  const { stage } = openImage()
  stage.setPointerCapture = vi.fn()
  stage.hasPointerCapture = () => true
  stage.releasePointerCapture = vi.fn()
  stage.getBoundingClientRect = () => new DOMRect(0, 0, 480, 300)
  const touch = (pointerId: number, clientX: number) => ({
    pointerId,
    button: 0,
    clientX,
    clientY: 150,
    pointerType: "touch",
  })
  fireEvent.pointerDown(stage, touch(1, 190))
  expect(stage.setPointerCapture).not.toHaveBeenCalled()
  fireEvent.click(button("Actual size"))
  fireEvent.pointerDown(stage, touch(1, 190))
  fireEvent.pointerDown(stage, touch(2, 290))
  fireEvent.pointerMove(stage, touch(2, 390))
  expect(scale()).toBe("200%")
  const canvas = variant("preview").parentElement
  expect(canvas?.style.transform).toBe("translate(50px)")
  fireEvent.lostPointerCapture(stage, touch(1, 190))
  fireEvent.pointerMove(stage, touch(2, 360))
  expect(canvas?.style.transform).toBe("translate(20px)")
  fireEvent.pointerCancel(stage, touch(2, 360))
  fireEvent.pointerMove(stage, touch(2, 300))
  expect(canvas?.style.transform).toBe("translate(20px)")
  fireEvent.pointerDown(stage, touch(3, 100))
  fireEvent.blur(window)
  expect(stage.releasePointerCapture).toHaveBeenCalledWith(3)
  expect(stage.hasAttribute("data-image-dragging")).toBe(false)
})
