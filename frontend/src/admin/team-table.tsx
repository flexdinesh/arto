import { Link } from "@tanstack/react-router"
import { DateTime, number } from "./page"
import { InviteState } from "./invites"
import type { Team } from "./schema"

export function TeamState({ team }: { team: Team }) {
  if (team.state === "pending") return <span className="status status--info">Pending</span>
  if (!team.enabledAdmins) return <span className="status status--bad">No team admin</span>
  return <span className="status status--ok">Active</span>
}

export function TeamTable({ rows, compact = false }: { rows: Team[]; compact?: boolean }) {
  return (
    <div className="table-wrap">
      <table className="data-table" role="table" aria-label="Teams">
        <thead>
          <tr>
            <th scope="col">Team</th>
            {!compact && <th scope="col">Slug</th>}
            <th scope="col">State</th>
            <th scope="col" className="is-num">
              Members
            </th>
            <th scope="col" className="is-num">
              Team admins
            </th>
            <th scope="col" className="is-num">
              Published
            </th>
            {!compact && (
              <>
                <th scope="col">Admin invitation</th>
                <th scope="col">Created</th>
              </>
            )}
          </tr>
        </thead>
        <tbody role="rowgroup">
          {rows.map((t) => (
            <tr role="row" key={t.id}>
              <th scope="row">
                <div className="cell-title">
                  <Link to="/admin/teams/$id" params={{ id: t.id }}>
                    {t.name}
                  </Link>
                  {!compact && t.installation && (
                    <span className="status-group--sm">
                      <span className="status status--plain">Installation</span>
                    </span>
                  )}
                </div>
              </th>
              {!compact && (
                <td data-label="Slug">
                  <span className="mono">{t.slug}</span>
                </td>
              )}
              <td data-label="State">
                <TeamState team={t} />
              </td>
              <td className="is-num" data-label="Members">
                {number(t.members)}
              </td>
              <td className="is-num" data-label="Team admins">
                {number(t.enabledAdmins)}
                {t.admins !== t.enabledAdmins && (
                  <span className="muted"> of {number(t.admins)}</span>
                )}
              </td>
              <td className="is-num" data-label="Published">
                {number(t.published)}
                {t.artifacts !== t.published && (
                  <span className="muted"> of {number(t.artifacts)}</span>
                )}
              </td>
              {!compact && (
                <>
                  <td data-label="Admin invitation">
                    <InviteState status={t.inviteStatus} />
                  </td>
                  <td data-label="Created">
                    <DateTime day date={t.createdAt} />
                  </td>
                </>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}
