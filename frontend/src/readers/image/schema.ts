import { z } from "zod"

export const imageInfo = z.strictObject({
  name: z.string().min(1),
  alt: z.string(),
  width: z.int().positive(),
  height: z.int().positive(),
  animated: z.boolean(),
  path: z.string().regex(/^\/_\/images\/[a-zA-Z0-9_-]+\/[1-9]\d*$/),
})
export type ImageInfo = z.infer<typeof imageInfo>
