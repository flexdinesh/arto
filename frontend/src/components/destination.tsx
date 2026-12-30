import { Link } from "@tanstack/react-router"
import type { ComponentProps } from "react"
import { parseSearch } from "@/urls"
// Go validates the return destination and builds pagination links. Keep
// repeated library filters intact when handing them to the router.
export function Destination({
  href,
  ...props
}: Omit<ComponentProps<"a">, "href"> & { href: string }) {
  const { pathname, search, hash } = new URL(href, location.href)
  if (pathname === "/admin") return <a href={href} {...props} />
  return (
    <Link to={pathname} search={parseSearch(search)} hash={hash.slice(1) || undefined} {...props} />
  )
}
