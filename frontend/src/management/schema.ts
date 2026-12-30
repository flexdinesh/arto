import { z } from "zod"
import type { components } from "@/api/generated"

const text = z.string()
const web = z.url({ protocol: /^https?$/ })
const date = z.iso.datetime({ offset: true })
const version = z.int().positive()
export const detailsSchema = z.object({
  version,
  canGroup: z.boolean(),
  facts: z.array(z.object({ label: text, value: text })),
  fileName: text,
  publishedAt: date.optional(),
  cover: z
    .literal("")
    .or(web)
    .or(text.regex(/^\/media\/[A-Za-z0-9._-]+$/)),
  canonical: z.literal("").or(web),
  owner: z
    .object({
      createdAt: date,
      slug: text,
      preview: z.object({ title: text, description: text, image: web }).optional(),
      revisions: z.array(
        z.object({
          version,
          createdAt: date,
          status: z.enum(["draft", "published"]),
          visibility: z.enum(["private", "team", "link"]),
          team: text,
          note: text,
          via: text,
        }),
      ),
    })
    .optional(),
}) satisfies z.ZodType<components["schemas"]["ArtifactDetails"]>

export type Details = z.infer<typeof detailsSchema>
