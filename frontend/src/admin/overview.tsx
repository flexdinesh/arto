import { Link } from "@tanstack/react-router"
import { AdminPage, number } from "./page"
import { overview } from "./schema"
import { TeamTable } from "./team-table"

function Count({
  label,
  count,
  invites = false,
}: {
  label: string
  count: number
  invites?: boolean
}) {
  return (
    <div className="summary__item">
      <dt className="ui-label">{label}</dt>
      <dd>
        <Link
          to={invites ? "/admin/invites" : "/admin/users"}
          aria-label={number(count) + " " + label}
        >
          {number(count)}
        </Link>
      </dd>
    </div>
  )
}

export function Overview() {
  return (
    <AdminPage title="Overview" path="" schema={overview}>
      {(data, session) => {
        const total = data.members + data.admins
        return (
          <>
            <div className="overview-grid">
              <section aria-labelledby="accounts-h">
                <header className="overview-head">
                  <h2 id="accounts-h">Accounts</h2>
                  <span>
                    {number(total)} {total === 1 ? "account" : "accounts"} in all
                  </span>
                </header>
                <dl className="summary summary--accounts">
                  <Count label="Members" count={data.members} />
                  <Count label="Admins" count={data.admins} />
                  <Count label="Active 7d" count={data.active7d} />
                  <Count label="Disabled" count={data.disabled} />
                  {data.activeInvites !== undefined && (
                    <Count label="Active invites" count={data.activeInvites} invites />
                  )}
                </dl>
              </section>
              <section aria-labelledby="content-h">
                <header className="overview-head">
                  <h2 id="content-h">Content</h2>
                  <span>across all members</span>
                </header>
                <dl className="summary summary--content">
                  <div className="summary__item">
                    <dt className="ui-label">Posts</dt>
                    <dd>
                      {number(data.published)}
                      <span className="summary__total"> / {number(data.posts)}</span>
                    </dd>
                    <dd className="summary__note">published / total</dd>
                  </div>
                  <div className="summary__item">
                    <dt className="ui-label">Images</dt>
                    <dd>{number(data.images)}</dd>
                    <dd className="summary__note">{data.storage} stored</dd>
                  </div>
                </dl>
              </section>
            </div>
            {data.teams.length > 0 && (
              <section aria-labelledby="teams-h">
                <header className="overview-head">
                  <h2 id="teams-h">Teams</h2>
                  <span>
                    {number(data.teamTotal)} {data.teamTotal === 1 ? "team" : "teams"}
                  </span>
                  <Link to="/admin/teams">
                    {data.teamTotal > data.teams.length ? "All teams" : "Manage teams"}
                  </Link>
                </header>
                <TeamTable compact rows={data.teams} />
              </section>
            )}
            {total <= 1 && data.teamTotal <= 1 && (
              <div className="empty empty--compact">
                <h2 className="empty__title">You’re the only account</h2>
                <p className="empty__text">
                  {session.teamsEnabled
                    ? "Create a team to start. Its team admin invites the members."
                    : "Invite someone to start. Members read and manage their own artifacts."}
                </p>
                <p className="empty__actions">
                  <Link
                    className="btn btn--primary"
                    to={session.teamsEnabled ? "/admin/teams" : "/admin/invites"}
                  >
                    {session.teamsEnabled ? "Create a team" : "Invite someone"}
                  </Link>
                </p>
              </div>
            )}
          </>
        )
      }}
    </AdminPage>
  )
}
