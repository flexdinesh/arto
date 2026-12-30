import { afterEach, expect, it, vi } from "vitest"
import { request, responses, type Session } from "./client"

const teamless: Session = {
  userId: "operator",
  displayName: "Operator",
  admin: true,
  teamsEnabled: true,
  local: false,
  home: "/admin",
  teamId: "",
  teams: [],
}

afterEach(() => vi.unstubAllGlobals())

it("accepts a teamless operator without inventing a library or membership", () => {
  expect(responses.session.parse(teamless)).toEqual(teamless)
  for (const home of ["//other.example/", "/admin/users", "/t/../", "/t/a/?next=/"]) {
    expect(responses.session.safeParse({ ...teamless, home }).success).toBe(false)
  }
})

it("keeps credentials on the UI origin and forwards cancellation to the session request", async () => {
  const fetchSession = vi.fn().mockResolvedValue(Response.json(teamless))
  vi.stubGlobal("fetch", fetchSession)
  const { signal } = new AbortController()
  const path = "/_/api/v1/session"
  await expect(request(path, responses.session, signal)).resolves.toEqual(teamless)
  expect(fetchSession).toHaveBeenCalledWith(
    path,
    expect.objectContaining({ credentials: "same-origin", mode: "same-origin", cache: "no-store", redirect: "error", signal }),
  )
})

it("reports session expiry before decoding an error document", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response("Sign in", { status: 401 })))
  await expect(request("/_/api/v1/session", responses.session, new AbortController().signal))
    .rejects.toMatchObject({ status: 401 })
})
