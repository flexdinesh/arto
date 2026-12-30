import { useState, type ReactNode } from "react"
import { useData, useSession, type Cache, type Session } from "@/api/client"
import { groupPath } from "@/api/pages"
import { Age, Load } from "@/components/common"
import { rememberGroup, useShellPlace } from "@/components/place"
import { LibrarySkeleton } from "@/components/skeletons"
import { Icon } from "@/components/icons"
import { Button } from "@/components/ui/button"
import { Link, useNavigate } from "@tanstack/react-router"
import { Destination, groupSearchFor } from "./navigation"
import { stringifySearch } from "@/urls"
import { Details, Heading, Problem, useGroupChange } from "./forms"
import { Items, itemSearch } from "./items"
import { pageSchema, type Page } from "./schema"
import type { GroupSearch } from "./search"
import { Access, GroupTools, More } from "./tools"

type Props = { id: string; kind: Page["kind"]; search: GroupSearch }

// The group's team, reported to the shell above.
function Placed({ home, children }: { home: string; children: ReactNode }) {
  useShellPlace({ home })
  return children
}

export function GroupPage({ id, kind, search }: Props) {
  rememberGroup((kind === "series" ? "/s/" : "/c/") + id)
  const query = useSession()
  const path = groupPath(id, kind, search)
  // Adding, editing and sharing are forms: they never start from a cached response.
  const cache = search.mode ? "form" : "read"
  return (
    <Load query={query} fallback={<LibrarySkeleton />}>
      {(session) => (
        <Read session={session} key={session.userId + path} path={path} cache={cache} />
      )}
    </Load>
  )
}

function Read({ session, path, cache }: { session: Session; path: string; cache: Cache }) {
  const [teamId] = useState(session.teamId)
  const query = useData({ ...session, teamId }, path, pageSchema, cache)
  return (
    <Load query={query} fallback={<LibrarySkeleton />}>
      {(g) => {
        const team = session.teams.find((t) => "/t/" + t.slug + "/" === g.home)
        return (
          <Placed home={g.home}>
            <Group key={g.mode} group={g} path={path} local={session.local} team={team?.name} />
          </Placed>
        )
      }}
    </Load>
  )
}

function Group({
  group: g,
  path,
  local,
  team,
}: {
  group: Page
  path: string
  local: boolean
  team?: string
}) {
  // A background refresh may update permissions and membership. Keep the
  // draft paired with its original version so a stale save gets a conflict.
  const [initialVersion] = useState(g.version)
  const change = useGroupChange(
    path,
    g.mode === "edit" || g.mode === "access" ? initialVersion : g.version,
  )
  const title = {
    add: "Add to " + g.title,
    edit: "Edit " + g.kind,
    access: "Share " + g.title,
    "": g.title,
  }[g.mode]
  const n = g.items.length
  const series = g.kind === "series"
  const first = g.items[0]
  const start =
    series && first ? (
      <Link className="btn btn--primary" to={first.path} search={itemSearch(g)}>
        Read from start
        <Icon name="arrow-right" />
      </Link>
    ) : null
  const tools = g.canCurate && <GroupTools group={g} local={local} />
  const done = groupSearchFor(g)
  const unavailable = g.canCurate && g.mode !== "add" ? g.count - n : 0
  return (
    <main id="main" className={g.mode ? "shell-page lib" : "shell-page lib group-page--app"}>
      <Heading
        kind={g.kind}
        title={title}
        back={g.mode ? g.path + stringifySearch(done) : g.back}
        backLabel={g.mode ? g.title : g.backLabel}
        teamless={g.home === "/admin"}
      >
        {g.mode ? (
          <Link className="btn" to={g.path} search={done}>
            {g.mode === "access" ? "Cancel" : "Done"}
          </Link>
        ) : (
          <>
            <div className="group-tools">
              {tools}
              {start}
            </div>
            {g.canCurate && <More group={g} local={local} change={change} />}
          </>
        )}
      </Heading>
      {!g.mode && (
        <div className="group-strip">
          <Destination className="art-bar__crumb" href={g.back}>
            <Icon name="arrow-left" small />
            {g.backLabel}
          </Destination>
          {tools}
        </div>
      )}
      <Problem change={change} />
      {g.mode === "edit" ? (
        <Details group={g} change={change} local={local} />
      ) : g.mode === "access" ? (
        <Access group={g} change={change} team={team} />
      ) : g.mode === "add" ? (
        <Find group={g} />
      ) : (
        <header className="group-intro">
          {g.description && <p className="group-intro__text">{g.description}</p>}
          <div className="group-intro__row">
            <div className="lib-facts">
              <span>
                {n} {series ? "part" : "artifact"}
                {n !== 1 && "s"}
              </span>
              {g.creator && <span>{g.creator}</span>}
              <span>
                Updated <Age date={g.updatedAt} />
              </span>
            </div>
            {start && <div className="group-read">{start}</div>}
            {g.canCurate && <div className="group-mobile-tools">{tools}</div>}
          </div>
        </header>
      )}
      {unavailable > 0 && (
        <div className="group-actions group-notice">
          <p>
            {unavailable} {unavailable === 1 ? "artifact is" : "artifacts are"} no longer available
            to you.
          </p>
          <Button
            disabled={change.disabled}
            onClick={() => change.submit({ action: "remove_unavailable" })}
          >
            Remove unavailable artifacts
          </Button>
        </div>
      )}
      {g.mode !== "access" && <Items group={g} change={change} />}
      {(g.previous || g.next) && (
        <nav className="pager" aria-label="Pagination">
          {g.previous && (
            <Destination className="btn" rel="prev" href={g.previous}>
              Previous
            </Destination>
          )}
          {g.next && (
            <Destination className="btn" rel="next" href={g.next}>
              Next
            </Destination>
          )}
        </nav>
      )}
    </main>
  )
}

function Find({ group: g }: { group: Page }) {
  const navigate = useNavigate()
  return (
    <form
      className="group-actions group-find"
      onSubmit={(event) => {
        event.preventDefault()
        const q = String(new FormData(event.currentTarget).get("q") ?? "")
        void navigate({ to: g.path, search: { ...groupSearchFor(g, "add"), q } })
      }}
    >
      <label className="field">
        <span className="field__label">Find an artifact</span>
        <input className="input" name="q" type="search" defaultValue={g.query} />
      </label>
      <Button type="submit">
        <Icon name="search" />
        Search
      </Button>
    </form>
  )
}
