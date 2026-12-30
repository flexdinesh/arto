import { useState } from "react"
import { z } from "zod"

// What Go answers to a form post that does not redirect: a refused form or a
// link that exists only in that response (internal/ui/formresponse.go). It is
// never put in Query, router state or storage.
const issuedLink = z.object({
  kind: z.enum(["invite", "team-admin", "password"]),
  url: z.url({ protocol: /^https?$/ }),
  email: z.string(),
  name: z.string().default(""),
  team: z.string().default(""),
  admin: z.boolean().default(false),
  created: z.boolean().default(false),
  expiresAt: z.iso.datetime({ offset: true }),
})
export type IssuedLink = z.infer<typeof issuedLink>

const formResponse = z.object({
  path: z.string().regex(/^\/[^/\\]/),
  form: z.string(),
  alert: z.string().default(""),
  errors: z.partialRecord(z.string(), z.string()).default({}),
  values: z.partialRecord(z.string(), z.string()).default({}),
  link: issuedLink.optional(),
})
export type FormResponse = z.infer<typeof formResponse>

const none: Omit<FormResponse, "path" | "form"> = { alert: "", errors: {}, values: {} }
let current: FormResponse | undefined

// Runs before the router starts: the document answers a POST, so the address
// becomes the page the form belongs to. A reload then reads that page again.
export function takeFormResponse() {
  const data = document.getElementById("form-response")
  if (!data) return
  data.remove()
  current = formResponse.parse(JSON.parse(data.textContent))
  history.replaceState(history.state, "", current.path)
}

export function clearFormResponse() {
  current = undefined
}

// The response to one form of the page on screen. Without a name it is the
// page's own: a refused action or a new link.
export function useFormResponse(form = "") {
  const [response] = useState(() =>
    current?.form === form && current.path === location.pathname ? current : none,
  )
  return response
}
