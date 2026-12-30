import { z } from "zod"
import type { components } from "@/api/generated"

type Schema = components["schemas"]
export type MediaImage = Schema["MediaImage"]
export type MediaView = Schema["MediaView"]

export const imageID = z.string().regex(/^[0-9a-f]{24}$/)
const count = z.int().nonnegative()
const image = z
  .strictObject({
    id: imageID,
    title: z.string(),
    alt: z.string(),
    ext: z.enum(["png", "jpg", "webp", "gif", "svg"]),
    path: z.string(),
    width: count.positive(),
    height: count.positive(),
    createdAt: z.iso.datetime({ offset: true }),
  })
  .refine(
    (item) => item.path === "/media/" + item.id + "." + item.ext,
  ) satisfies z.ZodType<MediaImage>

export const mediaPage = z.strictObject({
  items: z.array(image),
  total: count,
  offset: count,
  limit: count.positive(),
}) satisfies z.ZodType<Schema["Media"]>

export const mediaView = z.strictObject({
  image,
  size: count,
  position: count.positive(),
  total: count.positive(),
  offset: count,
  newer: imageID.or(z.literal("")),
  older: imageID.or(z.literal("")),
  uses: z.array(
    z.strictObject({
      title: z.string(),
      path: z.string().regex(/^\/p\/[^/\\?#]+$/),
      format: z.string(),
    }),
  ),
  useTotal: count,
}) satisfies z.ZodType<MediaView>
