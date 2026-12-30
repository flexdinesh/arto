import { Link } from "@tanstack/react-router"
import { useData, useSession, type Session } from "@/api/client"
import { Load } from "@/components/common"
import { SectionSkeleton } from "@/components/skeletons"
import { Section } from "@/components/section"
import { Button } from "@/components/ui/button"
import { Setting } from "@/settings/shared"
import { teamRemoval, type TeamRemoval } from "./schema"

export function TeamRemovalPage({ slug, user }: { slug: string; user: string }) {
  const session = useSession(slug)
  return (
    <Load query={session} fallback={<SectionSkeleton />}>
      {(value) => <Review session={value} user={user} />}
    </Load>
  )
}

function Review({ session, user }: { session: Session; user: string }) {
  const path = session.home + "_/api/v1/settings/members/" + encodeURIComponent(user) + "/remove"
  const query = useData(session, path, teamRemoval, "form")
  return (
    <Load query={query} fallback={<Section area="team" session={session} />}>
      {(data) => (
        <Section area="team" session={session} title={data.team}>
          <RemovalForm key={data.slug + "/" + data.id + "/" + data.private} data={data} />
        </Section>
      )}
    </Load>
  )
}

export function RemovalForm({ data }: { data: TeamRemoval }) {
  const { name, email, slug, team, id } = data
  return (
    <Setting
      id="remove"
      title={"Remove " + name + "?"}
      description={
        <p>
          <strong>{name}</strong>
          {email && " (" + email + ")"} loses access to {team} at once. Their team and link
          artifacts stay in the team. Their private ones stay hidden. Coming back needs a new
          invitation.
        </p>
      }
    >
      <form
        className="settings-stack"
        method="post"
        action={"/t/" + slug + "/settings/members/" + id + "/remove"}
      >
        {data.private > 0 ? (
          <div className="field">
            <label className="check check--danger">
              <input
                type="checkbox"
                id="delete-private"
                name="delete_private"
                value="yes"
                autoComplete="off"
                aria-describedby="delete-private-hint"
              />
              <span>
                Also delete their {data.private} private{" "}
                {data.private === 1 ? "artifact" : "artifacts"}
              </span>
            </label>
            <p className="field__hint" id="delete-private-hint">
              Private artifacts and drafts in this team, with their revisions. This can’t be undone.
            </p>
          </div>
        ) : (
          <p className="settings-note">They have no private artifacts here.</p>
        )}
        <p className="settings-actions">
          <Button type="submit" className="btn--danger">
            Remove from team
          </Button>
          <Link className="btn" to="/t/$slug/settings" params={{ slug }}>
            Cancel
          </Link>
        </p>
      </form>
    </Setting>
  )
}
