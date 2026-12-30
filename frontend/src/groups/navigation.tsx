export { Destination } from "@/components/destination"
import type { Page } from "./schema"

export function groupSearchFor(g: Page, mode?: "add" | "access" | "edit", sort = g.sort) {
  return { from: g.from || undefined, mode, sort: sort === "updated" ? undefined : sort }
}
