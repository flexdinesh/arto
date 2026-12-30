import { Link } from "@tanstack/react-router"
import { Alert, refused } from "@/components/form-feedback"
import { Button } from "@/components/ui/button"
import { useFormResponse } from "@/form-response"
import { Field, Setting } from "@/settings/shared"
import { Confirm } from "./confirm"
import type { TeamMember, TeamSettings } from "./schema"

function DateFact({ label, date }: { label: string; date: string }) {
  const value = new Date(date)
  return (
    <div>
      <dt className="ui-label">{label}</dt>
      <dd>
        <time dateTime={date} title={value.toUTCString()}>
          {value.toLocaleDateString("en-GB", { dateStyle: "medium", timeZone: "UTC" })}
        </time>
      </dd>
    </div>
  )
}

function Actions({ slug, member }: { slug: string; member: TeamMember }) {
  const { id, name, me, canPromote, canDemote, canRemove } = member
  if (!id || !(canPromote || canDemote || canRemove)) return null
  const action = "/t/" + slug + "/settings/members/" + id + "/role"
  return (
    <div className="item-list__actions">
      {canPromote && (
        <Confirm
          action={action}
          role="admin"
          label="Make admin"
          suffix={name}
          title="Make them an admin?"
          message={
            name + " can then invite people, change roles, remove members and edit the team."
          }
        />
      )}
      {canDemote && (
        <Confirm
          action={action}
          role="member"
          label="Make member"
          suffix={name}
          title="Change to member?"
          message={
            (me ? "You stay" : name + " stays") +
            " in the team as a member and can no longer manage it."
          }
        />
      )}
      {canRemove && (
        <Link
          className="btn btn--sm btn--danger-quiet"
          to="/t/$slug/settings/members/$user/remove"
          params={{ slug, user: id }}
        >
          Remove<span className="visually-hidden"> {name}</span>
        </Link>
      )}
    </div>
  )
}

export function Roster({ data }: { data: TeamSettings }) {
  const { members, admin, slug } = data
  return (
    <section className="settings-list" aria-labelledby="members-heading">
      <header>
        <h2 id="members-heading">
          Members <span className="muted num">{members.length.toLocaleString()}</span>
        </h2>
        {!admin ? (
          <p>You’re a member. Admins manage members, invitations and this team’s settings.</p>
        ) : (
          members.length === 1 && <p>You’re the only one here. Invite people below.</p>
        )}
      </header>
      <ul className="item-list">
        {members.map((member, index) => {
          const role = member.role === "admin" ? "Admin" : "Member"
          return (
            <li className="item-list__item" key={member.id ?? index}>
              <p className="item-list__head">
                <span className="item-list__name">
                  {member.name}
                  {member.me && " (you)"}
                </span>
                {admin && member.email && (
                  <span className="item-list__sub mono">{member.email}</span>
                )}
                {member.disabled ? (
                  <span className="status status--bad">Disabled</span>
                ) : (
                  <span className="status status--plain">{role}</span>
                )}
              </p>
              <dl className="item-list__meta">
                {member.disabled && (
                  <div>
                    <dt className="ui-label">Role</dt>
                    <dd>{role}</dd>
                  </div>
                )}
                <DateFact label="Joined" date={member.joinedAt} />
              </dl>
              {admin && <Actions member={member} slug={slug} />}
            </li>
          )
        })}
      </ul>
    </section>
  )
}

export function Invitations({
  admin,
  base,
}: {
  admin: NonNullable<TeamSettings["admin"]>
  base: string
}) {
  const { site, validHours, invites } = admin
  const { alert, errors, values } = useFormResponse("invite")
  return (
    <>
      <Setting
        id="invite"
        title="Invite people"
        description={
          <p>
            Each link works once, only for the invited address, and expires after {validHours}{" "}
            hours. {site} doesn’t send email. You share the link.
          </p>
        }
      >
        <form className="settings-stack" action={base + "/invites"} method="post">
          <Alert text={alert} />
          <Field id="invite-email" label="Email" error={errors.email}>
            <input
              className="input"
              type="email"
              required
              autoComplete="off"
              name="email"
              id="invite-email"
              placeholder="name@example.com"
              defaultValue={values.email}
              {...refused("invite-email", errors.email)}
            />
          </Field>
          <Field
            id="invite-role"
            label="Role"
            error={errors.role}
            hint="Admins manage members, invitations and team settings."
          >
            <select
              className="select"
              name="role"
              id="invite-role"
              defaultValue={values.role ?? "member"}
              {...refused("invite-role", errors.role, "invite-role-hint")}
            >
              <option value="member">Member</option>
              <option value="admin">Admin</option>
            </select>
          </Field>
          <Button type="submit" variant="primary">
            Create invite link
          </Button>
        </form>
      </Setting>
      <section className="settings-list" aria-labelledby="invites-heading">
        <header>
          <h2 id="invites-heading">
            Pending invites <span className="muted num">{invites.length.toLocaleString()}</span>
          </h2>
        </header>
        {!invites.length ? (
          <p>
            No pending invites. Links you create are shown once. Revoke one here if it went to the
            wrong place.
          </p>
        ) : (
          <ul className="item-list">
            {invites.map((invite) => (
              <li key={invite.id} className="item-list__item">
                <p className="item-list__head">
                  <span className="item-list__name">{invite.email}</span>
                  {invite.active ? (
                    <span className="status status--info">Pending</span>
                  ) : (
                    <span className="status status--idle">Expired</span>
                  )}
                </p>
                <dl className="item-list__meta">
                  <div>
                    <dt className="ui-label">Role</dt>
                    <dd>{invite.role === "admin" ? "Admin" : "Member"}</dd>
                  </div>
                  <DateFact label="Expires" date={invite.expiresAt} />
                </dl>
                <div className="item-list__actions">
                  <Confirm
                    action={base + "/invites/" + invite.id + "/revoke"}
                    label="Revoke"
                    suffix={"invitation for " + invite.email}
                    title="Revoke this invitation?"
                    confirm="Revoke invitation"
                    message={
                      "The invitation for " +
                      invite.email +
                      " stops working. You can invite them again later."
                    }
                  />
                </div>
              </li>
            ))}
          </ul>
        )}
      </section>
    </>
  )
}
