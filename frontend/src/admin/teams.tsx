import { Link } from "@tanstack/react-router"
import { RequestError } from "@/api/client"
import { Failure } from "@/components/common"
import { Alert } from "@/components/form-feedback"
import { Button } from "@/components/ui/button"
import { useFormResponse } from "@/form-response"
import { AdminPage, DateTime, number } from "./page"
import { Field } from "./forms"
import { InviteTable } from "./invites"
import { TeamState, TeamTable } from "./team-table"
import { detail, id as teamID, teams, type Team } from "./schema"

function TeamFields({ team, form }: { team?: Team; form: ReturnType<typeof useFormResponse> }) {
  const { alert, errors, values } = form
  return (
    <>
      <Alert text={alert} />
      <Field
        name="name"
        label="Team name"
        value={values.name ?? team?.name}
        error={errors.name}
        hint="Up to 80 characters. Names don’t have to be unique."
      />
      <Field
        name="slug"
        label="Slug"
        optional={!team}
        value={values.slug ?? team?.slug}
        error={errors.slug}
        hint={
          team
            ? "Links with the old slug stop working when you change it."
            : "Used in team links. 2 to 40 characters: lowercase letters, digits and single hyphens, starting with a letter, and not a reserved word. Leave empty to derive it from the team name."
        }
      />
    </>
  )
}

function CreateTeam({ validHours }: { validHours: number }) {
  const form = useFormResponse("team")
  return (
    <form className="settings-stack" method="post" action="/admin/teams">
      <TeamFields form={form} />
      <Field
        name="email"
        label="First team admin’s email"
        value={form.values.email}
        error={form.errors.email}
        hint={
          "An existing account becomes its admin now. Anyone else gets a single-use admin invitation, valid for " +
          validHours +
          " hours."
        }
      />
      <Button type="submit" variant="primary">
        Create team
      </Button>
    </form>
  )
}

function EditTeam({ team }: { team: Team }) {
  return (
    <form className="settings-stack" method="post" action={"/admin/teams/" + team.id}>
      <TeamFields team={team} form={useFormResponse("edit")} />
      <Button type="submit">Save</Button>
    </form>
  )
}

function IssueInvite({
  team,
  email,
  validHours,
}: {
  team: Team
  email?: string
  validHours: number
}) {
  const { errors, values } = useFormResponse("invite")
  return (
    <form
      className="settings-stack"
      method="post"
      action={"/admin/teams/" + team.id + "/admin-invite"}
    >
      <Field
        name="email"
        label="Team admin’s email"
        value={values.email ?? email}
        error={errors.email}
        hint={
          "A single-use link, valid for " +
          validHours +
          " hours. It replaces any pending admin invitation for this team."
        }
      />
      <Button type="submit" variant="primary">
        Issue invitation
      </Button>
    </form>
  )
}

export function Teams() {
  return (
    <AdminPage
      title="Teams"
      path="/teams"
      schema={teams}
      actions={({ teams }) => (
        <span className="page-head__count">{number(teams.length)} · By name</span>
      )}
    >
      {({ teams, validHours }) => (
        <>
          <section className="settings-section" aria-labelledby="new-team-h">
            <header>
              <h2 id="new-team-h">New team</h2>
              <p>
                Use the first team admin’s email. If they need an account, you’ll get an invitation
                link to send them.
              </p>
              <p>
                Creating a team lets you see its counts. It doesn’t give you membership or access to
                artifacts. Team admins invite and manage members in their team’s settings.
              </p>
            </header>
            <CreateTeam validHours={validHours} />
          </section>
          {teams.length ? (
            <TeamTable rows={teams} />
          ) : (
            <div className="empty empty--compact">
              <h2 className="empty__title">No teams yet</h2>
              <p className="empty__text">
                Create one above. A team invited by link stays pending until its first team admin
                accepts.
              </p>
            </div>
          )}
        </>
      )}
    </AdminPage>
  )
}

function TeamFacts({ team: t }: { team: Team }) {
  return (
    <section className="settings-section" aria-labelledby="team-h">
      <h2 id="team-h">Team</h2>
      <dl className="settings-facts">
        <dt>State</dt>
        <dd>
          <TeamState team={t} />
          <span className="settings-note">
            {t.state === "pending"
              ? "Grants nothing until its first team admin accepts."
              : t.enabledAdmins
                ? "Its team admins manage members in the team’s settings."
                : "Issue an admin invitation to recover the team. Members stay."}
          </span>
        </dd>
        <dt>Created</dt>
        <dd>
          <DateTime day date={t.createdAt} />
        </dd>
        <dt>Members</dt>
        <dd className="num">{number(t.members)}</dd>
        <dt>Team admins</dt>
        <dd className="num">
          {number(t.enabledAdmins)} enabled
          {t.admins !== t.enabledAdmins && <span className="muted"> of {number(t.admins)}</span>}
        </dd>
        <dt>Artifacts</dt>
        <dd className="num">
          {number(t.published)} published <span className="muted">of {number(t.artifacts)}</span>
        </dd>
        <dt>Slug</dt>
        <dd className="mono">{t.slug}</dd>
        <dt>ID</dt>
        <dd className="mono">{t.id}</dd>
        {t.installation && (
          <>
            <dt>Kind</dt>
            <dd>
              Installation
              <span className="settings-note">
                The team every account uses while teams are turned off.
              </span>
            </dd>
          </>
        )}
      </dl>
    </section>
  )
}

export function TeamDetail({ id }: { id: string }) {
  if (!teamID.safeParse(id).success)
    return <Failure error={new RequestError(404)} retry={() => location.reload()} />
  return (
    <AdminPage
      path={"/teams/" + id}
      schema={detail.refine((data) => data.team.id === id)}
      title={({ team }) => team.name}
      actions={() => (
        <Link className="btn section-head-back" to="/admin/teams">
          Back to teams
        </Link>
      )}
    >
      {({ team, invite, canIssue, validHours }) => (
        <>
          <TeamFacts team={team} />
          <section className="settings-section" aria-labelledby="edit-h">
            <header>
              <h2 id="edit-h">Name and slug</h2>
              <p>The slug must be unique.</p>
            </header>
            <EditTeam team={team} />
          </section>
          {(invite || canIssue) && (
            <section className="settings-list" aria-labelledby="admin-invite-h">
              <header>
                <h2 id="admin-invite-h">Admin invitation</h2>
              </header>
              {invite ? (
                <InviteTable rows={[invite]} team={team.id} />
              ) : (
                <p>No pending admin invitation. Issue one below to give the team a team admin.</p>
              )}
            </section>
          )}
          {canIssue ? (
            <section className="settings-section" aria-labelledby="issue-h">
              <header>
                <h2 id="issue-h">
                  {invite ? "Issue a new admin invitation" : "Issue an admin invitation"}
                </h2>
              </header>
              <IssueInvite team={team} email={invite?.email} validHours={validHours} />
            </section>
          ) : (
            <p className="admin-note">
              This team has an enabled team admin, who invites and manages its members. Admins can
              issue an admin invitation again only if it loses every enabled team admin.
            </p>
          )}
        </>
      )}
    </AdminPage>
  )
}
