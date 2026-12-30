import { Link } from "@tanstack/react-router"
import { Age } from "@/components/common"
import { Button } from "@/components/ui/button"
import { AdminPage, DateTime, number } from "./page"
import { Confirm } from "./forms"
import { users, type User } from "./schema"

export function Users() {
  return (
    <AdminPage
      path="/users"
      title="Users"
      schema={users}
      actions={({ users }, s) => (
        <>
          <span className="page-head__count hidden md:block">
            {number(users.length)} {users.length === 1 ? "account" : "accounts"} · Oldest first
          </span>
          {!s.teamsEnabled && (
            <Link className="btn btn--primary" to="/admin/invites">
              Invite someone
            </Link>
          )}
        </>
      )}
    >
      {({ users }, s) => (
        <div className="table-wrap">
          <table role="table" className="data-table" aria-label="Accounts">
            <thead>
              <tr>
                <th scope="col">Account</th>
                <th scope="col">Role</th>
                {s.teamsEnabled && <th scope="col">Teams</th>}
                <th scope="col">Created</th>
                <th scope="col">Last seen</th>
                <th scope="col">Status</th>
                <th scope="col">
                  <span className="visually-hidden">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody role="rowgroup">
              {users.map((u) => (
                <tr key={u.id} role="row">
                  <th scope="row">
                    {u.displayName}
                    {u.id === s.userId && <span className="muted"> (you)</span>}
                    <span className="account-email">{u.email}</span>
                  </th>
                  <td data-label="Role">{u.admin ? "Admin" : "Member"}</td>
                  {s.teamsEnabled && (
                    <td data-label="Teams">
                      {u.teams ? number(u.teams) : <span className="muted">None</span>}
                    </td>
                  )}
                  <td data-label="Created">
                    <DateTime date={u.createdAt} day />
                  </td>
                  <td data-label="Last seen">
                    {u.lastSeenAt ? (
                      <Age date={u.lastSeenAt} />
                    ) : (
                      <span className="muted">never</span>
                    )}
                  </td>
                  <td data-label="Status">
                    {u.disabled ? (
                      <span className="status status--bad">Disabled</span>
                    ) : (
                      <span className="status status--ok">Active</span>
                    )}
                  </td>
                  <td>
                    <div className="row-actions">
                      {u.id !== s.userId && <UserActions user={u} />}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </AdminPage>
  )
}

function UserActions({ user }: { user: User }) {
  const path = "/admin/users/" + user.id + "/"
  const name = user.displayName
  const account = name + " (" + user.email + ")"
  return (
    <>
      {!user.disabled && (
        <Confirm
          action={path + "password-link"}
          label="Reset link"
          name={"Reset link for " + name}
          title="Make a set-password link?"
          confirm="Make link"
          danger={false}
          message={
            "This makes a one-time link that lets " +
            account +
            " choose a new password. Their earlier set-password links stop working."
          }
        />
      )}
      {user.admin ? (
        <Confirm
          action={path + "remove-admin"}
          label="Remove admin"
          name={"Remove admin: " + name}
          title="Remove admin access?"
          confirm="Remove admin"
          message={
            account +
            " becomes a member and loses access to Admin. Their account and content stay as they are."
          }
        />
      ) : (
        <form method="post" action={path + "make-admin"}>
          <Button type="submit" className="btn--sm" aria-label={"Make admin: " + name}>
            Make admin
          </Button>
        </form>
      )}
      {user.disabled ? (
        <form method="post" action={path + "enable"}>
          <Button type="submit" className="btn--sm" aria-label={"Enable " + name}>
            Enable
          </Button>
        </form>
      ) : (
        <Confirm
          action={path + "disable"}
          label="Disable"
          name={"Disable " + name}
          title="Disable this user?"
          confirm="Disable user"
          message={
            account + " will be signed out everywhere and can’t sign in until enabled again."
          }
        />
      )}
    </>
  )
}
