// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it } from "vitest"
import { cleanup, render, screen } from "@testing-library/react"
import { PageFeedback } from "./components/form-feedback"
import { clearFormResponse, takeFormResponse } from "./form-response"
import { PersonaForm } from "./settings/personas"

function answer(response: unknown) {
  const data = document.createElement("script")
  data.type = "application/json"
  data.id = "form-response"
  data.textContent = JSON.stringify(response)
  document.body.append(data)
  takeFormResponse()
  expect(document.getElementById("form-response")).toBeNull()
}

beforeEach(() => history.replaceState(null, "", "/settings/personas/new"))
afterEach(() => {
  cleanup()
  clearFormResponse()
})

it("puts a refused form back on its own page with what was typed", () => {
  answer({
    path: "/settings/personas",
    form: "persona",
    errors: { handle: "Handle is taken." },
    values: { handle: "mine", name: "Kept name" },
  })
  expect(location.pathname).toBe("/settings/personas")
  const view = render(<PersonaForm />)
  const handle = screen.getByLabelText<HTMLInputElement>("Handle")
  expect(handle.value).toBe("mine")
  expect(handle.getAttribute("aria-invalid")).toBe("true")
  expect(screen.getByText("Handle is taken.").id).toBe("handle-error")
  expect(document.activeElement).toBe(handle)
  expect(screen.getByLabelText<HTMLInputElement>("Name").value).toBe("Kept name")
  view.unmount()

  // The same form on another page is a new form.
  history.replaceState(null, "", "/settings/personas/other")
  render(<PersonaForm />)
  expect(screen.getByLabelText<HTMLInputElement>("Handle").value).toBe("")
})

it("shows a new link once and only on the page that made it", () => {
  const url = "https://arto.example/join/secret"
  answer({
    path: "/admin/invites",
    form: "",
    link: {
      kind: "invite",
      url,
      email: "new@example.com",
      team: "Crew",
      expiresAt: "2026-10-02T00:00:00Z",
    },
  })
  const view = render(<PageFeedback />)
  expect(screen.getByLabelText<HTMLInputElement>("Link").value).toBe(url)
  view.unmount()
  clearFormResponse()
  render(<PageFeedback />)
  expect(screen.queryByLabelText("Link")).toBeNull()
  expect(JSON.stringify(history.state)).not.toContain("secret")
})

it("refuses an address outside the app", () => {
  for (const path of ["//evil.example", "https://evil.example"]) {
    expect(() => answer({ path, form: "" })).toThrow()
    document.getElementById("form-response")?.remove()
  }
  expect(location.pathname).toBe("/settings/personas/new")
})
