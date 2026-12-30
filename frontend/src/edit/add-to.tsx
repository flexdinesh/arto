import { Destination } from "@/components/destination"
import { useEffect, useRef, useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { useNavigate } from "@tanstack/react-router"
import { z } from "zod"
import { useData, useSession, type Session } from "@/api/client"
import { Failure, Load } from "@/components/common"
import { FormSkeleton } from "@/components/skeletons"
import { Icon } from "@/components/icons"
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

const candidate = z.object({
  id: z.string().regex(/^[a-z0-9]{1,64}$/),
  title: z.string(),
  count: z.number().int().nonnegative(),
  version: positive,
  in: z.boolean(),
}) satisfies z.ZodType<Schema["AddToCandidate"]>
type Candidate = z.infer<typeof candidate>
const newGroup = z.string().regex(/^\/(?:t\/[a-z0-9-]+\/)?groups\/new\?/)
const addTo = z.object({
  label: z.string(),
  home,
  backUrl: artifactPath,
  newCollection: newGroup,
  newSeries: newGroup.optional(),
  inSeries: z.string().min(1).optional(),
  query: z.string(),
  more: z.boolean(),
  collections: z.array(candidate),
  series: z.array(candidate),
  error: z.string().optional(),
}) satisfies z.ZodType<Schema["AddToPage"]>

type Props = EditProps & { initial: string }
export function AddToPage(props: Props) {
  const session = useSession()
  return (
    <Load query={session} fallback={<FormSkeleton />}>
      {(user) => <Picker key={user.userId + "/" + user.teamId} session={user} {...props} />}
    </Load>
  )
}

function Picker({ session, id, from, group, initial }: Props & { session: Session }) {
  const [value, setValue] = useState(initial)
  const navigate = useNavigate()
  const search = useRef<HTMLInputElement>(null)
  const client = useQueryClient()
  const path =
    "/_/api/v1/artifacts/" +
    encodeURIComponent(id) +
    "/add-to" +
    stringifySearch({ from, q: initial })
  const query = useData(session, path, addTo, "form")
  const page = query.data
  const change = useMutation({
    retry: false,
    gcTime: 0,
    mutationFn: (row: Candidate) =>
      submit(
        path,
        new URLSearchParams({
          group: row.id,
          action: row.in ? "remove" : "add",
          expected_version: String(row.version),
        }),
        addTo,
      ),
  })
  const pending = value.trim() !== initial
  const busy = pending || query.isFetching || change.isPending
  useEffect(() => {
    if (matchMedia("(pointer: fine)").matches) search.current?.focus()
  }, [])
  useEffect(() => {
    if (!pending) return
    const timer = window.setTimeout(() => {
      void navigate({
        to: "/p/$id/add-to",
        params: { id },
        search: { from, group, q: value.trim() },
        replace: true,
        resetScroll: false,
      })
    }, 150)
    return () => window.clearTimeout(timer)
  }, [value, pending, navigate, from, group, id])

  if (query.isError) return <Failure error={query.error} retry={query.refetch} />

  function toggle(row: Candidate) {
    if (busy) return
    change.mutate(row, {
      onSuccess(result) {
        if ("redirect" in result) {
          // A choice saves in place. Reload the filtered list, including counts
          // and the current series even when it is outside this filter.
          void query.refetch()
        } else if ("page" in result) {
          const key = [session.userId, session.teamId, path]
          void client.cancelQueries({ queryKey: key, exact: true })
          client.setQueryData(key, result.page)
        }
      },
      onError() {
        void query.refetch()
      },
    })
  }

  function options(rows: Candidate[], series: boolean) {
    if (!rows.length && !(series && page?.inSeries)) return null
    const name = series ? "Series" : "Collections"
    return (
      <section aria-label={name}>
        <h2 className="add-to__label">{name}</h2>
        {series && (
          <p className="add-to__note">
            {page?.inSeries
              ? "In “" + page.inSeries + "”. Take it out to choose another series."
              : "Added as the last part."}
          </p>
        )}
        {rows.map((row) => {
          const unit = series ? "part" : "artifact"
          return (
            <Button
              key={row.id}
              variant="plain"
              className="pick__option"
              role="checkbox"
              aria-checked={row.in}
              disabled={series && !!page?.inSeries && !row.in}
              aria-disabled={(series && !!page?.inSeries && !row.in) || busy}
              onClick={() => toggle(row)}
            >
              <span className="pick__box" aria-hidden="true">
                <Icon name="check" />
              </span>
              <Icon name={series ? "series" : "folder"} small />
              <span className="pick__label">{row.title}</span>
              <span className="pick__count">
                {row.count} {unit}
                {row.count === 1 ? "" : "s"}
              </span>
            </Button>
          )
        })}
      </section>
    )
  }
  const row = change.variables
  const count = page ? page.collections.length + page.series.length : 0
  const message = change.isError
    ? "Couldn’t confirm the change. Check the list and try again."
    : change.data && "error" in change.data
      ? change.data.error
      : page?.error
  return (
    <EditShell
      title="Add to collection or series"
      label={page?.label}
      home={page?.home}
      back={page && inGroup(page.backUrl, group)}
    >
      <div className="add-to">
        <form className="pick__filter" role="search" onSubmit={(event) => event.preventDefault()}>
          <Icon name="search" small />
          <input
            ref={search}
            type="search"
            name="q"
            value={value}
            readOnly={change.isPending}
            autoComplete="off"
            aria-label="Find a collection or series"
            placeholder="Find a collection or series"
            onChange={(event) => {
              setValue(event.target.value)
              change.reset()
            }}
          />
        </form>
        <p className="visually-hidden" role="status">
          {busy
            ? change.isPending
              ? "Saving…"
              : "Finding groups…"
            : row && change.data && "redirect" in change.data
              ? (row.in ? "Taken out of " : "Added to ") + row.title
              : count + (count === 1 ? " match" : " matches")}
        </p>
        <div className="add-to__list" aria-busy={busy}>
          {message && <Alert>{message}</Alert>}
          {page ? (
            <>
              {options(page.collections, false)}
              {options(page.series, true)}
              {!count && (
                <p className="add-to__note add-to__none">
                  {page.query
                    ? "Nothing matches “" + page.query + "”."
                    : "No collections or series yet."}
                </p>
              )}
              {page.more && (
                <p className="add-to__note add-to__none">More exist. Find them by title.</p>
              )}
            </>
          ) : (
            <p className="add-to__note add-to__none">Finding groups…</p>
          )}
        </div>
        {page && (
          <div className="add-to__new">
            <Destination className="pick__option" href={inGroup(page.newCollection, group)}>
              <Icon name="plus" small />
              <span className="pick__label">New collection…</span>
            </Destination>
            {!page.inSeries && page.newSeries && (
              <Destination className="pick__option" href={inGroup(page.newSeries, group)}>
                <Icon name="plus" small />
                <span className="pick__label">New series…</span>
              </Destination>
            )}
          </div>
        )}
      </div>
    </EditShell>
  )
}
