// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest"
import { cleanup, render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { CodePanel, ConnectedApp } from "./agents"
import { PersonaForm } from "./personas"
import { Profile } from "./profile"

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

function submitted(label: string, path: string) {
  const form = screen.getByRole("button", { name: label }).closest("form")
  if (!form) throw new Error("Expected native form")
  expect(form.method).toBe("post")
  expect(form.getAttribute("action")).toBe(path)
  return Object.fromEntries(new FormData(form))
}

it("submits only the fields for the chosen account action", async () => {
  const user = userEvent.setup()
  const data = {
    siteName: "Arto",
    email: "reader@example.com",
    displayName: "Reader",
    notice: "",
    hasPassword: true,
    defaultVisibility: "private",
    visibilityOptions: [
      { value: "private", label: "Private", hint: "Only you" },
      { value: "link", label: "Unlisted", hint: "Anyone with link" },
    ],
    privacyUrl: "",
    termsUrl: "",
  }
  const view = render(<Profile data={data} />)
  await user.type(screen.getByLabelText("Display name"), " One")
  await user.type(screen.getByLabelText("Current password"), "old password")
  await user.type(screen.getByLabelText("New password"), "new password")
  await user.selectOptions(screen.getByLabelText("Default visibility"), "link")
  expect(submitted("Save profile", "/settings/profile")).toEqual({ display_name: "Reader One" })
  expect(submitted("Save artifact settings", "/settings/posts")).toEqual({
    default_visibility: "link",
  })
  expect(submitted("Change password", "/settings/password")).toEqual({
    current_password: "old password",
    new_password: "new password",
  })
  view.rerender(<Profile data={{ ...data, hasPassword: false, visibilityOptions: [] }} />)
  expect(screen.queryByLabelText("Current password")).toBeNull()
  expect(screen.queryByLabelText("Default visibility")).toBeNull()
})

it("links the operator's own privacy policy and terms, only when set", () => {
  const data = {
    siteName: "Arto",
    email: "reader@example.com",
    displayName: "Reader",
    notice: "",
    hasPassword: false,
    defaultVisibility: "private",
    visibilityOptions: [],
    privacyUrl: "https://example.com/privacy",
    termsUrl: "",
  }
  const view = render(<Profile data={data} />)
  expect(screen.getByRole("link", { name: /privacy/i }).getAttribute("href")).toBe(
    "https://example.com/privacy",
  )
  expect(screen.queryByRole("link", { name: /terms/i })).toBeNull()
  view.rerender(<Profile data={{ ...data, privacyUrl: "" }} />)
  expect(screen.queryByRole("link", { name: /privacy/i })).toBeNull()
})

it("posts a rename to the original persona and retains the brief", async () => {
  const user = userEvent.setup()
  const data = {
    notice: "",
    persona: { handle: "old", name: "Writer", archived: false, postCount: 2 },
    brief: "Keep it short.\nUse examples.",
  }
  render(<PersonaForm data={data} />)
  const handle = screen.getByLabelText("Handle")
  await user.clear(handle)
  await user.type(handle, "new")
  expect(submitted("Save persona", "/settings/personas/old")).toEqual({
    name: "Writer",
    handle: "new",
    brief: data.brief,
  })
})

it("copies the entire multiline setup command", async () => {
  const user = userEvent.setup()
  vi.stubGlobal("isSecureContext", true)
  const write = vi.spyOn(navigator.clipboard, "writeText")
  const command = "register example\nlogin example"
  render(<CodePanel label="Codex" code={command} />)
  await user.click(screen.getByRole("button", { name: "Copy Codex" }))
  expect(write).toHaveBeenCalledWith(command)
})

it("requires confirmation to revoke and hides unavailable actions", async () => {
  const user = userEvent.setup()
  const app = {
    id: "one",
    clientName: "Client",
    teamName: "Docs",
    createdAt: "2026-01-01T00:00:00Z",
    expiresAt: "2026-02-01T00:00:00Z",
  }
  const view = render(
    <ConnectedApp connection={{ ...app, status: "No team access", revocable: true }} />,
  )
  // jsdom does not implement native dialog methods.
  const dialog = view.container.querySelector("dialog")
  if (!dialog) throw new Error("Missing confirmation dialog")
  dialog.showModal = () => {
    dialog.open = true
  }
  dialog.close = () => {
    dialog.open = false
  }
  expect(screen.queryByRole("button", { name: "Revoke access" })).toBeNull()
  await user.click(screen.getByRole("button", { name: "Revoke Client" }))
  expect(submitted("Revoke access", "/settings/connections/one/revoke")).toEqual({})
  await user.click(screen.getByRole("button", { name: "Cancel" }))
  expect(screen.queryByRole("dialog")).toBeNull()
  view.rerender(<ConnectedApp connection={{ ...app, status: "Revoked", revocable: false }} />)
  expect(screen.queryByRole("button", { name: /Revoke/ })).toBeNull()
})
