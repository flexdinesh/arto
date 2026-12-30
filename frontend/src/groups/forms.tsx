import { useMutation } from "@tanstack/react-query"
import { useNavigate } from "@tanstack/react-router"
import { useLayoutEffect, useRef, type ReactNode } from "react"
import { z } from "zod"
import { postForm, RequestError } from "@/api/client"
import { parseSearch } from "@/urls"
import { Button } from "@/components/ui/button"
import { Navigation } from "@/components/shell"
import { SearchButton } from "@/components/search"
import { Icon } from "@/components/icons"
import { Destination } from "./navigation"
import { redirectSchema, type GroupForm, type Page } from "./schema"

class GroupValidationError extends Error {}
const rejection = z.object({ error: z.string() })

export function useGroupChange(path: string, version?: number) {
  const navigate = useNavigate()
  const current = useRef(version)
  const mutation = useMutation({
    retry: false,
    gcTime: 0,
    mutationFn: async (values: Record<string, string>) => {
      const fields = new URLSearchParams(values)
      if (current.current !== undefined) fields.set("version", String(current.current))
      const response = await postForm(path, fields)
      if (response.status === 400)
        throw new GroupValidationError("Couldn’t save these changes. Check the form and try again.")
      if (response.status === 422) {
        const message = rejection.parse(await response.json()).error
        throw new GroupValidationError(message.replace(/^[a-z0-9_]+: /, ""))
      }
      if (!response.ok) throw new RequestError(response.status)
      return redirectSchema.parse(await response.json())
    },
    onSuccess: ({ redirect, version: next }) => {
      if (next > 0) current.current = next
      const target = new URL(redirect, location.href)
      void navigate({
        to: target.pathname,
        search: parseSearch(target.search),
        hash: target.hash.slice(1) || undefined,
        replace: true,
      })
    },
  })
  const { error, isPending, isSuccess, mutate } = mutation
  const conflict = error instanceof RequestError && error.status === 409
  return {
    disabled: isPending || isSuccess || conflict,
    submit: mutate,
    error,
    conflict,
  }
}
export type Change = ReturnType<typeof useGroupChange>

export function Problem({ change }: { change: Change }) {
  const ref = useRef<HTMLDivElement>(null)
  const { error, conflict } = change
  useLayoutEffect(() => {
    if (error) ref.current?.focus()
  }, [error])
  if (!error) return null
  const status = error instanceof RequestError ? error.status : 0
  const message = conflict
    ? "This group changed. Review the latest version before trying again."
    : status === 404
      ? "This group or artifact is no longer available."
      : status === 401
        ? "Your session ended. Sign in again to continue."
        : error instanceof GroupValidationError
          ? error.message
          : "Couldn’t save this change. Check your connection and try again."
  return (
    <div ref={ref} tabIndex={-1} className="flash flash--error app-flash" role="alert">
      <span>{message}</span>
      {(conflict || status === 401 || status === 404) && (
        <Button onClick={() => location.reload()}>Reload page</Button>
      )}
    </div>
  )
}

export function Heading({
  title,
  kind,
  back,
  backLabel,
  children,
  teamless = false,
}: {
  title: string
  kind: Page["kind"]
  back: string
  backLabel: string
  children?: ReactNode
  teamless?: boolean
}) {
  return (
    <>
      <title>{title + " · Arto"}</title>
      <header className="page-head">
        {!teamless && <Navigation />}
        <Destination
          className="icon-btn page-head__back"
          href={back}
          aria-label={"Back to " + backLabel}
        >
          <Icon name="arrow-left" />
        </Destination>
        <div className="page-head__text">
          <Icon name={kind === "series" ? "series" : "folder"} className="page-head__icon" />
          <h1 className="page-head__title">{title}</h1>
        </div>
        <div className="page-head__actions">
          {!teamless && <SearchButton />}
          {children}
        </div>
      </header>
    </>
  )
}

export function Details({
  group,
  change,
  local,
}: {
  group: GroupForm | Page
  change: Change
  local: boolean
}) {
  const edit = "version" in group
  return (
    <form
      className="group-form"
      onSubmit={(event) => {
        event.preventDefault()
        const fields = new FormData(event.currentTarget)
        change.submit({
          ...(edit ? { action: "edit" } : {}),
          title: String(fields.get("title")),
          description: String(fields.get("description")),
        })
      }}
    >
      {!edit && group.artifact && (
        <p className="group-form__note">Starts with “{group.artifact}”.</p>
      )}
      <label className="field">
        <span className="field__label">Title</span>
        <input className="input" name="title" defaultValue={edit ? group.title : ""} required />
      </label>
      <label className="field">
        <span className="field__label">
          Description <span className="muted">(optional)</span>
        </span>
        <textarea
          className="input textarea"
          name="description"
          rows={3}
          defaultValue={edit ? group.description : ""}
        />
      </label>
      <div className="group-actions">
        <Button type="submit" variant="primary" disabled={change.disabled}>
          {edit ? "Save details" : "Create " + group.kind}
        </Button>
        {!edit && (
          <>
            <Destination className="btn btn--quiet" href={group.back}>
              Cancel
            </Destination>
            {!local && (
              <span className="status status--plain">
                <Icon name="lock" small />
                Private
              </span>
            )}
          </>
        )}
      </div>
    </form>
  )
}
