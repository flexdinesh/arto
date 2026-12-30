import { Button } from "@/components/ui/button"
import { useFormResponse } from "@/form-response"
import { AdminPage, DateTime, number } from "./page"
import { Confirm, Field } from "./forms"
import { invites, type Invite } from "./schema"

export function Invites() {
  return (
    <AdminPage
      title="Invites"
      path="/invites"
      schema={invites}
      actions={({ invites }) => (
        <span className="page-head__count">{number(invites.length)} · Newest first</span>
      )}
    >
      {({ teamName, validHours, invites }) => (
        <>
          <section className="settings-section" aria-labelledby="new-invite-h">
            <header>
              <h2 id="new-invite-h">New invite</h2>
              <p>
                Each invitation adds one member to {teamName}. An existing account joins, or a new
                one is created. To make someone an admin, use the Users page after they join.
              </p>
            </header>
            <InviteForm validHours={validHours} />
          </section>
          {invites.length ? (
            <InviteTable rows={invites} />
          ) : (
            <div className="empty empty--compact">
              <h2 className="empty__title">No invites yet</h2>
              <p className="empty__text">
                Create one above, then send its link. Each link adds one member.
              </p>
            </div>
          )}
        </>
      )}
    </AdminPage>
  )
}

function InviteForm({ validHours }: { validHours: number }) {
  const { errors, values } = useFormResponse("invite")
  return (
    <form className="invite-form" method="post" action="/admin/invites">
      <Field
        name="email"
        label="Email"
        value={values.email}
        error={errors.email}
        hint={"Single use, for this address only. Valid for " + validHours + " hours."}
      />
      <Button type="submit" variant="primary">
        Create invite
      </Button>
    </form>
  )
}

export function InviteState({ status }: { status?: Invite["status"] }) {
  if (!status) return <span className="muted">None</span>
  return status === "active" ? (
    <span className="status status--info">Sent</span>
  ) : (
    <span className="status status--need">Expired</span>
  )
}

export function InviteTable({ rows, team }: { rows: Invite[]; team?: string }) {
  return (
    <div className="table-wrap">
      <table className="data-table" role="table" aria-label={team ? "Admin invitation" : "Invites"}>
        <thead>
          <tr>
            <th scope="col">For</th>
            <th scope="col">Created</th>
            <th scope="col">Expires</th>
            <th scope="col">Status</th>
            <th scope="col">
              <span className="visually-hidden">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody role="rowgroup">
          {rows.map(({ id, email, createdAt, expiresAt, status }) => (
            <tr key={id} role="row">
              <th scope="row">{email}</th>
              <td data-label="Created">
                <DateTime date={createdAt} />
              </td>
              <td data-label="Expires">
                <DateTime date={expiresAt} />
              </td>
              <td data-label="Status">
                {team ? (
                  <InviteState status={status} />
                ) : (
                  <span
                    className={status === "active" ? "status status--info" : "status status--idle"}
                  >
                    {status.charAt(0).toUpperCase() + status.slice(1)}
                  </span>
                )}
              </td>
              <td>
                <div className="row-actions">
                  {team ? (
                    <Confirm
                      action={"/admin/teams/" + team + "/admin-invite/" + id + "/revoke"}
                      label="Cancel"
                      name={"Cancel admin invitation for " + email}
                      title="Cancel this invitation?"
                      confirm="Cancel invitation"
                      message={
                        "The admin invitation for " +
                        email +
                        " stops working. The team stays as it is."
                      }
                    />
                  ) : (
                    status === "active" && (
                      <Confirm
                        action={"/admin/invites/" + id + "/revoke"}
                        label="Revoke"
                        name={"Revoke invitation for " + email}
                        title="Revoke this invite?"
                        confirm="Revoke invite"
                        message={
                          "The invite for " +
                          email +
                          " will stop working. Anyone who already has the link can’t use it."
                        }
                      />
                    )
                  )}
                </div>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}
