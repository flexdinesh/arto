import { z } from "zod"

export const sourceSchema = z.object({
  facts: z.string(),
  startsInsideLine: z.boolean(),
  continues: z.boolean(),
  lines: z.array(z.object({ number: z.int().positive(), html: z.string() })),
  previous: z.string(),
  next: z.string(),
})

export type SourcePage = z.infer<typeof sourceSchema>
