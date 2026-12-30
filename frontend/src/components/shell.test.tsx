// @vitest-environment jsdom
import { afterEach, expect, it } from "vitest"
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react"
import { Navigation } from "./shell"

afterEach(() => {
  cleanup()
  document.documentElement.removeAttribute("data-rail-collapsed")
})

// js/rail.js hides the sidebar when its edge is dragged past the minimum; the
// menu button's state follows without a click.
it("follows a sidebar hidden by its edge", () => {
  render(<Navigation />)
  const toggle = screen
    .getAllByRole("button", { name: "Navigation" })
    .find((button) => button.classList.contains("nav-toggle--rail"))
  expect(toggle?.getAttribute("aria-expanded")).toBe("true")
  act(() => {
    document.documentElement.setAttribute("data-rail-collapsed", "")
    document.dispatchEvent(new CustomEvent("arto:rail", { detail: { collapsed: true } }))
  })
  expect(toggle?.getAttribute("aria-expanded")).toBe("false")
})

// A skeleton's bar and the page's bar may both hold the button for a moment.
it("keeps every menu button in step", () => {
  render(
    <>
      <Navigation />
      <Navigation />
    </>,
  )
  const toggles = screen
    .getAllByRole("button", { name: "Navigation" })
    .filter((button) => button.classList.contains("nav-toggle--rail"))
  const [first] = toggles
  expect(toggles).toHaveLength(2)
  if (!first) throw new Error("no menu button")
  fireEvent.click(first)
  expect(toggles.map((button) => button.getAttribute("aria-expanded"))).toEqual(["false", "false"])
})
