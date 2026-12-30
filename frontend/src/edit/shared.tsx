import { useEffect, type ReactNode } from "react"
import { z } from "zod"
import { postForm, RequestError } from "@/api/client"
import type { components } from "@/api/generated"
import { Format, Icon } from "@/components/icons"
import { SearchButton } from "@/components/search"
import { Navigation } from "@/components/shell"
import { useShellPlace } from "@/components/place"
import { parseSearch, type Reading } from "@/urls"
import { useNavigate } from "@tanstack/react-router"
import { Destination } from "@/components/destination"

export function inGroup(path: string, group?: string) {
  if (!group) return path
  const url = new URL(path, location.href)
  url.searchParams.set("group", group)
  return url.pathname + url.search + url.hash
}

export type EditProps = { id: string; group?: string; from: Reading["from"] }
export type Schema = components["schemas"]
export const home = z.string().regex(/^\/(?:t\/[a-z0-9-]+\/)?$/)
export const artifactPath = z.string().regex(/^\/p\/[a-z0-9-]+(?:[?#].*)?$/)
export const positive = z.number().int().positive()

const saved = z.object({
  redirect: z.string().regex(/^\/p\/[a-z0-9-]+(?:\/add-to)?(?:\?.*)?$/),
}) satisfies z.ZodType<Schema["EditRedirect"]>
const badForm = z.object({ error: z.string().min(1) }) satisfies z.ZodType<Schema["Error"]>

export async function submit<T>(
  path: string,
  fields: URLSearchParams,
  page: z.ZodType<T>,
): Promise<Schema["EditRedirect"] | { page: T } | { error: string }> {
  const response = await postForm(path, fields)
  if (response.ok) return saved.parse(await response.json())
  if (response.status === 409 || response.status === 422)
    return { page: page.parse(await response.json()) }
  if (response.status === 400) {
    badForm.parse(await response.json())
    return { error: "Couldn’t save these changes. Check the form and try again." }
  }
  throw new RequestError(response.status)
}

export function Alert({ children }: { children: ReactNode }) {
  return (
    <div className="flash flash--error" role="alert" tabIndex={-1}>
      <p className="flash__text">{children}</p>
    </div>
  )
}

export function EditShell({
  title,
  label,
  format,
  home,
  back,
  children,
}: {
  title: string
  label?: string
  format?: string
  home?: string
  back?: string
  children: ReactNode
}) {
  const navigate = useNavigate()
  useShellPlace({ home })
  const backLabel = format ? "Back to Details" : "Back to artifact"
  const artifact = label && (
    <span className="metadata-page__artifact">
      {format && <Format format={format} />}
      <span>{label}</span>
    </span>
  )
  useEffect(() => {
    function exit(event: KeyboardEvent) {
      if (
        !back ||
        event.key !== "Escape" ||
        event.defaultPrevented ||
        event.isComposing ||
        event.altKey ||
        event.ctrlKey ||
        event.metaKey ||
        document.querySelector("dialog[open], :popover-open, [data-popup-open]")
      )
        return
      const url = new URL(back, location.href)
      void navigate({
        to: url.pathname,
        search: parseSearch(url.search),
        hash: url.hash.slice(1) || undefined,
      })
    }
    document.addEventListener("keydown", exit)
    return () => document.removeEventListener("keydown", exit)
  }, [back, navigate])
  return (
    <>
      <title>{[title, label, "Arto"].filter(Boolean).join(" · ")}</title>
      <main id="main" className={format ? "shell-page metadata-page" : "shell-page"}>
        <header className="page-head">
          <Navigation />
          {back && (
            <Destination
              href={back}
              className="icon-btn page-head__back"
              title={backLabel}
              aria-label={backLabel}
              aria-keyshortcuts="Escape"
            >
              <Icon name="arrow-left" />
            </Destination>
          )}
          <div className="page-head__text">
            <h1 className="page-head__title">{title}</h1>
            {artifact && <p className="comment-line">{artifact}</p>}
          </div>
          <div className="page-head__actions">
            <SearchButton />
          </div>
        </header>
        {artifact && <p className="comment-line px-4 pt-3 md:hidden">{artifact}</p>}
        {children}
      </main>
    </>
  )
}
