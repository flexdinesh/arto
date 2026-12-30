// @vitest-environment jsdom
import { afterEach, expect, it } from "vitest"
import { cleanup, render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import type { Artifact, Session } from "@/api/client"
import { Pickers } from "./controls"
import { detailsSchema } from "./schema"

afterEach(cleanup)

const artifact: Artifact = {
  id: "doc",
  title: "Checklist",
  format: "page",
  path: "/p/checklist--doc",
  home: "/",
  version: 2,
  status: "draft",
  visibility: "private",
  summary: "",
  updatedAt: "2026-01-01T00:00:00Z",
  bodyHtml: "",
  byline: "",
  canEdit: true,
  canDelete: true,
  hasSource: true,
  canCopy: true,
  copyUrl: "",
  downloadUrl: "/_/source/doc",
}

const session: Session = {
  userId: "owner",
  displayName: "Owner",
  home: "/",
  teamId: "abc",
  admin: false,
  local: false,
  teamsEnabled: true,
  teams: [{ name: "Research", id: "abc", slug: "research", admin: true }],
}

it.each([
  { local: true, teamsEnabled: false },
  { local: false, teamsEnabled: false },
  { local: false, teamsEnabled: true },
])(
  "posts available changes with the reader panel and library return (local=$local, teams=$teamsEnabled)",
  async ({ local, teamsEnabled }) => {
    const user = userEvent.setup()
    render(
      <Pickers
        artifact={artifact}
        session={{ ...session, local, teamsEnabled }}
        from="type=json&type=page"
        panel="revisions"
      />,
    )
    function checkOption(label: RegExp, name: string, value: string) {
      const form = screen.getByRole("button", { name: label }).closest("form")
      if (!form) throw new Error("Missing POST form")
      expect(form.method).toBe("post")
      expect(form.getAttribute("action")).toBe("/p/doc/" + name + "?from=type%3Djson%26type%3Dpage")
      expect(Object.fromEntries(new FormData(form))).toEqual({ [name]: value, panel: "revisions" })
    }
    await user.click(screen.getByRole("button", { name: "Status: Draft" }))
    await screen.findByRole("button", { name: /^Published/ })
    checkOption(/^Published/, "status", "published")
    await user.keyboard("{Escape}")
    if (local) {
      expect(screen.queryByRole("button", { name: /Visibility/ })).toBeNull()
      return
    }
    await user.click(screen.getByRole("button", { name: "Visibility: Private" }))
    await screen.findByRole("button", { name: /^Unlisted/ })
    checkOption(/^Unlisted/, "visibility", "link")
    if (teamsEnabled) checkOption(/^Team.*Research/, "visibility", "team")
    else expect(screen.queryByRole("button", { name: /^Team/ })).toBeNull()
  },
)

it("rejects unsafe metadata links and incomplete history", () => {
  const data = {
    version: 1,
    canGroup: false,
    fileName: "",
    cover: "/media/cover.png",
    canonical: "https://example.com",
    facts: [],
  }
  expect(detailsSchema.safeParse(data).success).toBe(true)
  expect(detailsSchema.safeParse({ ...data, canonical: "javascript:alert(1)" }).success).toBe(false)
  expect(detailsSchema.safeParse({ ...data, cover: "//outside.example.com" }).success).toBe(false)
  expect(
    detailsSchema.safeParse({
      ...data,
      owner: { slug: "doc", createdAt: artifact.updatedAt, revisions: [{ version: 1 }] },
    }).success,
  ).toBe(false)
})
