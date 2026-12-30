// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest"
import { cleanup, render, screen, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { DesignReader } from "."

const props = {
  id: "example",
  title: "Huts",
  version: 3,
  screens: [
    {
      key: "find",
      name: "Find",
      options: [
        { key: "a", label: "A", name: "List" },
        { key: "b", label: "B", name: "Map" },
      ],
    },
    { key: "booked", name: "Booked" },
  ],
}

beforeEach(() => {
  vi.stubGlobal("isSecureContext", true)
  vi.stubGlobal("matchMedia", () => Object.assign(new EventTarget(), { matches: false }))
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect() {}
    },
  )
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

const frames = () => [...document.querySelectorAll("iframe")]
const sources = () => frames().map((frame) => frame.getAttribute("src"))

it("shows one sandboxed screen at a time and compares on request", async () => {
  const user = userEvent.setup()
  const onView = vi.fn()
  const view = render(<DesignReader {...props} view={{ option: "b", theme: "dark" }} onView={onView} />)
  expect(sources()).toEqual(["/_/artifacts/example?screen=find&option=b"])
  expect(frames()[0]?.getAttribute("sandbox")).toBe("allow-scripts")
  expect(frames()[0]?.dataset.scheme).toBe("dark")

  await user.selectOptions(screen.getByRole("combobox", { name: "Compare" }), "options")
  expect(sources()).toEqual(["/_/artifacts/example?screen=find&option=a", "/_/artifacts/example?screen=find&option=b"])

  await user.click(within(screen.getByRole("navigation")).getByRole("button", { name: "Booked" }))
  expect(sources()).toEqual(["/_/artifacts/example?screen=booked"])
  expect(onView).toHaveBeenLastCalledWith({ screen: "booked", theme: "dark" })

  await user.click(screen.getByTitle("Copy reference"))
  expect(await navigator.clipboard.readText()).toBe("“Huts” v3, screen “Booked”, desktop 1440px, dark")
  view.unmount()
  expect(frames()).toHaveLength(0)
})
