import { expect, it } from "vitest"
import { responses, type Artifact } from "./client"

const original = "/_/files/item/2/original"
const file = {
  format: "csv",
  name: "source.csv",
  sizeBytes: 4,
  lines: 2,
  originalUrl: original,
  pageUrl: "/_/files/item/2/page",
  workerUrl: "/static/js/csv-worker.js?v=abcdef",
  hasHeader: false,
  raggedRecords: 1,
  formulaCells: 0,
  sheet: {
    total: 2,
    matched: 2,
    columns: 2,
    hasHeader: false,
    columnStart: 0,
    rowStart: 0,
    headers: null,
    rows: [
      { record: 1, cells: [{ text: "a", more: false }, { text: "", more: false, pending: false }] },
      { record: 2, cells: [{ text: "c", more: false }, null] },
    ],
  },
} satisfies NonNullable<Artifact["file"]>

const artifact: Artifact = {
  id: "item",
  path: "/p/source--item",
  title: "Source",
  format: "csv",
  version: 2,
  bodyHtml: "",
  updatedAt: "2026-09-01T00:00:00Z",
  byline: "Writer",
  home: "/",
  visibility: "private",
  status: "draft",
  summary: "",
  copyUrl: "",
  canEdit: true,
  canDelete: true,
  downloadUrl: original,
  hasSource: true,
  canCopy: true,
  file,
}

it("keeps empty and missing cells distinct and binds previews to their original", () => {
  expect(responses.artifact.parse(artifact)).toEqual(artifact)
  for (const invalid of [
    { version: 1 },
    { format: "json" },
    { file: undefined },
    { file: { ...file, sheet: undefined } },
    { file: { ...file, workerUrl: "/static/js/file-worker.js?v=abcdef" } },
    { downloadUrl: "/_/files/other/2/original" },
  ]) {
    expect(responses.artifact.safeParse({ ...artifact, ...invalid }).success).toBe(false)
  }
})
