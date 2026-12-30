import { useEffect, useRef, useState } from "react"
import { useMutation } from "@tanstack/react-query"
import { z } from "zod"
import { RequestError, useData, useSession, type Session } from "@/api/client"
import { Failure, Load } from "@/components/common"
import { FormSkeleton } from "@/components/skeletons"
import { Button } from "@/components/ui/button"
import { stringifySearch } from "@/urls"
import {
  Alert,
  EditShell,
  artifactPath,
  home,
  submit,
  positive,
  type EditProps,
  inGroup,
  type Schema,
} from "./shared"

const text = z.string()
const metadata = z.object({
  label: text,
  format: text,
  home,
  detailsUrl: artifactPath,
  version: positive,
  titleRequired: z.boolean(),
  coverEligible: z.boolean(),
  maxTitle: positive,
  maxSlug: positive,
  maxSummary: positive,
  title: text,
  summary: text,
  alt: text,
  cover: text,
  canonical: text,
  slug: text,
  conflict: z.boolean(),
  errors: z.record(text, text).optional(),
}) satisfies z.ZodType<Schema["MetadataEdit"]>
type Metadata = z.infer<typeof metadata>

export function MetadataPage({ id, from, group }: EditProps) {
  const session = useSession()
  const path =
    "/_/api/v1/artifacts/" + encodeURIComponent(id) + "/metadata" + stringifySearch({ from })
  return (
    <Load query={session} fallback={<FormSkeleton />}>
      {(user) => <Read key={user.userId + path} session={user} path={path} group={group} />}
    </Load>
  )
}

type Props = { session: Session; path: string; group?: string }
function Read(props: Props) {
  // The artifact owns its team. Another tab changing the default team must not reset a draft.
  const [teamId] = useState(props.session.teamId)
  const query = useData({ ...props.session, teamId }, props.path, metadata, "form")
  return (
    <Load query={query} fallback={<FormSkeleton />}>
      {(page) => <Form {...props} initial={page} />}
    </Load>
  )
}

function coverHint(local: boolean, page: Metadata) {
  if (local)
    return "Use an HTTP(S) URL or a /media/ path. Clear it to restore the library’s default preview."
  if (!page.cover)
    return "Use an HTTPS raster image or a raster image under /media/ for link previews. Clear it to restore the generated card."
  return page.coverEligible
    ? "This URL can be used in published link previews. Clear it to restore the generated card."
    : "Published link previews will use the generated card. Use an HTTPS raster image or a raster image under /media/ to show a cover."
}

function Form({ session, path, initial, group }: Props & { initial: Metadata }) {
  // Keep the version paired with the inputs across background refetches.
  // Only an explicit submission may replace the draft with reconciled fields.
  const [page, setPage] = useState(initial)
  const form = useRef<HTMLFormElement>(null)
  const save = useMutation({
    retry: false,
    gcTime: 0,
    mutationFn: (fields: URLSearchParams) => submit(path, fields, metadata),
  })
  useEffect(() => {
    form.current?.querySelector<HTMLElement>('[role="alert"], [aria-invalid="true"]')?.focus()
  }, [page, save.error, save.data])
  if (save.error instanceof RequestError && save.error.status === 404)
    return <Failure error={save.error} retry={() => location.reload()} />

  function field(name: string, label: string, value: string, hint: string, required = false) {
    const error = page.errors?.[name]
    const id = "metadata-" + name
    const props = {
      id,
      name,
      defaultValue: value,
      required,
      readOnly: save.isPending,
      "aria-invalid": error ? true : undefined,
      "aria-describedby": id + "-hint" + (error ? " " + id + "-error" : ""),
    }
    const url = name.endsWith("_url")
    return (
      <div className="field">
        <label className="field__label" htmlFor={id}>
          {label}
          {!required && <span className="muted"> (optional)</span>}
        </label>
        {name === "summary" || name === "alt_text" ? (
          <textarea className="input textarea" rows={3} {...props} />
        ) : (
          <input
            className="input"
            inputMode={url ? "url" : undefined}
            spellCheck={url || name === "slug" ? false : undefined}
            autoCapitalize={url || name === "slug" ? "off" : undefined}
            {...props}
          />
        )}
        <p className="field__hint" id={id + "-hint"}>
          {hint}
        </p>
        {error && (
          <p className="field__error" id={id + "-error"}>
            {error}
          </p>
        )}
      </div>
    )
  }

  return (
    <EditShell
      title="Edit metadata"
      label={page.label}
      format={page.format}
      home={page.home}
      back={save.isPending ? undefined : inGroup(page.detailsUrl, group)}
    >
      <form
        className="metadata-form"
        key={page.version}
        ref={form}
        noValidate
        autoComplete="off"
        aria-busy={save.isPending}
        onSubmit={(event) => {
          event.preventDefault()
          if (save.isPending) return
          const fields = new URLSearchParams({ expected_version: String(page.version) })
          for (const [name, value] of new FormData(event.currentTarget)) {
            if (typeof value === "string") fields.set(name, value)
          }
          save.mutate(fields, {
            onSuccess(result) {
              if ("redirect" in result) location.assign(inGroup(result.redirect, group))
              else if ("page" in result) setPage(result.page)
            },
          })
        }}
      >
        {save.isError ? (
          <Alert>Couldn’t confirm the save. Check your connection and try again.</Alert>
        ) : save.data && "error" in save.data ? (
          <Alert>{save.data.error}</Alert>
        ) : (
          page.conflict && (
            <Alert>
              This artifact changed while you were editing. Its current title is “{page.label}” (v
              {page.version}). Review the values below and save again to apply your edits.
            </Alert>
          )
        )}
        {field(
          "title",
          "Title",
          page.title,
          "Up to " +
            page.maxTitle +
            " characters." +
            (page.titleRequired ? "" : " Keep it blank to use the existing display title."),
          page.titleRequired,
        )}
        {field(
          "summary",
          "Summary",
          page.summary,
          "Up to " +
            page.maxSummary +
            " characters. Clearing it restores the default preview text.",
        )}
        {page.format === "image"
          ? field(
              "alt_text",
              "Alt text",
              page.alt,
              "Describe what someone needs to know if they cannot see the image. Up to 300 characters.",
              true,
            )
          : field("cover_image_url", "Cover image URL", page.cover, coverHint(session.local, page))}
        {field(
          "canonical_url",
          "Canonical URL",
          page.canonical,
          "An absolute HTTP(S) URL for the original publication.",
        )}
        {field(
          "slug",
          "Slug",
          page.slug,
          "Up to " +
            page.maxSlug +
            " characters. Edit it to change the address or clear it to generate one. Existing links with the artifact ID still work.",
        )}
        <div className="metadata-form__actions">
          <Button variant="primary" type="submit" disabled={save.isPending}>
            {save.isPending ? "Saving…" : "Save"}
          </Button>
          <a
            className="btn btn--quiet"
            href={save.isPending ? undefined : inGroup(page.detailsUrl, group)}
            aria-keyshortcuts="Escape"
          >
            Cancel
          </a>
          <span className="visually-hidden" role="status">
            {save.isPending && "Saving metadata…"}
          </span>
        </div>
      </form>
    </EditShell>
  )
}
