import { z } from "zod"
import type { components } from "@/api/generated"
import { csvInfo } from "@/readers/csv/schema"
import { jsonInfo } from "@/readers/json/schema"
import { textInfo } from "@/readers/text/schema"
import { imageInfo } from "@/readers/image/schema"

type Schema = components["schemas"]
const text = z.string()
const count = z.int().nonnegative()
const positive = count.positive()
const flag = z.boolean()
const link = z
  .literal("")
  .or(text.regex(/^\/p\/[a-z0-9]{1,64}\/revisions\/[1-9]\d*(?:\/diff)?(?:[?#].*)?$/))
const header = {
  id: text.regex(/^[a-z0-9]{1,64}$/),
  title: text,
  path: text.regex(/^\/p\/[a-z0-9-]+$/),
  home: text.regex(/^\/(?:t\/[a-z0-9-]+\/)?$/),
  version: positive,
  total: positive,
  format: z.enum([
    "page",
    "markdown",
    "slides",
    "html",
    "design",
    "mermaid",
    "txt",
    "log",
    "json",
    "csv",
    "image",
  ]),
  saved: z.iso.datetime({ offset: true }),
  note: text,
  via: text,
  newer: link,
  older: link,
}

// Current-reader schemas intentionally reject revision endpoints. Validate
// the same worker payloads here, then bind every URL to the saved version.
const endpoints = { originalUrl: text, pageUrl: text }
const reader = z.discriminatedUnion("format", [
  z.object({ ...textInfo.shape, ...endpoints }),
  z.object({ ...csvInfo.shape, ...endpoints }),
  z.object({ ...jsonInfo.shape, ...endpoints }),
])
const file = z.object({
  version: positive,
  name: text,
  sizeBytes: count,
  sha256: text.regex(/^[a-f0-9]{64}$/),
  lines: count,
  downloadUrl: text,
  formulaCells: count,
  records: count,
  root: text,
  depth: count,
  mime: text,
  frames: count,
  image: imageInfo.extend({ path: text }).optional(),
  reader: reader.optional(),
  page: z
    .object({
      rows: z
        .array(
          z.object({
            line: positive,
            offset: count,
            text,
            continued: flag,
            partial: flag.optional(),
            level: count.max(6),
          }),
        )
        .max(96),
      previous: link,
      next: link,
      startsInsideLine: flag,
      continues: flag,
      message: text,
      reload: link,
    })
    .optional(),
  cell: z
    .object({ record: positive, column: text, text, missing: flag, continued: flag, next: link })
    .optional(),
})
export type HistoryFile = z.infer<typeof file>

function matches(f: HistoryFile, id: string, version: number, format: string) {
  const key = id + "/revisions/" + version
  const base = "/_/files/" + key + "/"
  if (f.version !== version || f.downloadUrl !== base + "original") return false
  if (format === "image") return !f.page && !f.reader && f.image?.path === "/_/images/" + key
  if (f.image || !["txt", "log", "csv", "json"].includes(format)) return false
  const r = f.reader
  if (!r) return true
  if (
    f.page ||
    r.format !== format ||
    r.originalUrl !== f.downloadUrl ||
    r.pageUrl !== base + "page"
  )
    return false
  if (r.format === "csv")
    return r.sheet.hasHeader === r.hasHeader && r.formulaCells === f.formulaCells
  if (r.format === "json") return true
  return r.levelsUrl === (r.format === "log" ? base + "levels" : "")
}

export const revision = z
  .object({
    ...header,
    persona: text,
    snapshot: z.array(z.object({ label: text, value: text })),
    body: text,
    htmlSource: text,
    file: file.optional(),
  })
  .refine(
    ({ file: f, id, version, format, total }) =>
      version <= total &&
      (f
        ? matches(f, id, version, format) && !!(f.image || f.reader || f.page)
        : !["txt", "log", "csv", "json", "image"].includes(format)),
  ) satisfies z.ZodType<Schema["HistoryRevision"]>

const lines = z.object({
  added: count,
  removed: count,
  rows: z.array(
    z.object({
      gap: count,
      kind: z.enum(["", "ins", "del"]),
      old: count,
      new: count,
      text,
      continued: flag,
    }),
  ),
})
export const diff = z
  .object({
    ...header,
    fields: z.array(
      z.object({
        label: text,
        changed: flag,
        was: text,
        now: text,
        emptyText: text,
        unavailable: flag,
      }),
    ),
    body: lines.optional(),
    html: lines.optional(),
    file: lines
      .extend({
        before: file,
        after: file,
        large: flag,
        unchanged: flag,
        previous: link,
        next: link,
      })
      .optional(),
  })
  .refine(({ version, total, format, id, fields, body, html, file: f }) => {
    if (version > total) return false
    if (version === 1) return !body && !html && !f && !fields.length
    if (!f) return !!body
    return (
      !body &&
      !html &&
      matches(f.before, id, version - 1, format) &&
      matches(f.after, id, version, format)
    )
  }) satisfies z.ZodType<Schema["HistoryDiff"]>

export type Revision = z.infer<typeof revision>
export type Diff = z.infer<typeof diff>
export type Lines = z.infer<typeof lines>
