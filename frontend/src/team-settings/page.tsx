import { Link } from "@tanstack/react-router"
import { useLayoutEffect } from "react"
import { useData, useSession, type Session } from "@/api/client"
import { Load } from "@/components/common"
import { SectionSkeleton } from "@/components/skeletons"
import { Alert, PageFeedback, refused } from "@/components/form-feedback"
import { Section } from "@/components/section"
import { Button } from "@/components/ui/button"
import { useFormResponse } from "@/form-response"
import { Field, Notice, Setting } from "@/settings/shared"
import { stringifySearch } from "@/urls"
import { Confirm } from "./confirm"
import { Invitations, Roster } from "./roster"
import { teamSettings, type TeamSettings } from "./schema"

export function TeamSettingsPage({ slug, notice }: { slug: string; notice?: string }) {
  const session = useSession(slug)
  return (
    <Load query={session} fallback={<SectionSkeleton />}>
      {(value) => <Settings session={value} notice={notice} />}
    </Load>
  )
}

function Settings({ session, notice }: { session: Session; notice?: string }) {
  const query = useData(
    session,
    session.home + "_/api/v1/settings" + stringifySearch({ notice }),
    teamSettings,
    "form",
  )
  return (
    <Load query={query} fallback={<Section area="team" session={session} />}>
      {(data) => (
        <Section area="team" session={session} title={data.name}>
          <TeamForms key={session.teamId} data={data} />
        </Section>
      )}
    </Load>
  )
}

export function TeamForms({ data }: { data: TeamSettings }) {
  const base = "/t/" + data.slug + "/settings"
  const defaults = useFormResponse("defaults")
  const team = useFormResponse("team")
  useLayoutEffect(() => {
    // The native notification POST redirects before its target is mounted.
    if (location.hash === "#notifications")
      document.getElementById("notifications")?.scrollIntoView()
  }, [])
  return (
    <>
      <Notice text={data.notice} />
      <PageFeedback />
      <Roster data={data} />
      {data.admin && <Invitations admin={data.admin} base={base} />}
      <Setting
        id="default"
        title="Your default"
        description={
          <p id="visibility-hint">
            Applies to new artifacts you and your agents create in {data.name}. Existing ones keep
            theirs.
          </p>
        }
      >
        <form className="settings-stack" action={base + "/defaults"} method="post">
          <Field
            id="visibility"
            label="Default visibility for your new artifacts"
            error={defaults.errors.visibility}
          >
            <select
              id="visibility"
              name="visibility"
              className="select"
              defaultValue={data.override}
              {...refused("visibility", defaults.errors.visibility, "visibility-hint")}
            >
              {data.choices.map((choice) => (
                <option key={choice.value} value={choice.value}>
                  {choice.label}
                  {choice.hint && " (" + choice.hint + ")"}
                </option>
              ))}
            </select>
          </Field>
          <Button type="submit">Save default</Button>
        </form>
      </Setting>
      <section
        className="settings-section"
        id="notifications"
        aria-labelledby="team-notifications-heading"
      >
        <header>
          <h2 id="team-notifications-heading">Notifications</h2>
          <p id="publish_push-hint">
            When someone else in {data.name} first publishes a Team or Unlisted artifact, you’ll get
            a notification on each device you’ve enabled.
          </p>
        </header>
        <form className="settings-stack" method="post" action={base + "/notifications"}>
          <label className="check">
            <input
              type="checkbox"
              id="publish_push"
              name="publish_push"
              value="on"
              defaultChecked={data.publishPush}
              aria-describedby="publish_push-hint"
            />
            <span>Notify me when teammates publish</span>
          </label>
          {!data.hasDevices && (
            <p className="settings-note">
              None of your devices get notifications yet.{" "}
              <Link to="/settings/notifications">Turn them on in Notifications</Link>.
            </p>
          )}
          <Button type="submit">Save notifications</Button>
        </form>
      </section>
      <Setting id="team" title="Team">
        {data.admin ? (
          <form className="settings-stack" action={base + "/team"} method="post">
            <Alert text={team.alert} />
            <Field id="team-name" label="Team name" error={team.errors.name}>
              <input
                className="input"
                id="team-name"
                name="name"
                autoComplete="off"
                required
                maxLength={80}
                defaultValue={team.values.name ?? data.name}
                {...refused("team-name", team.errors.name)}
              />
            </Field>
            <Field
              id="team-slug"
              label="Address"
              error={team.errors.slug}
              hint={
                "The library lives at /t/" +
                data.slug +
                "/. 2 to 40 characters: lowercase letters, digits and single hyphens, starting with a letter, and not a reserved word. Changing it breaks old /t/ links. Artifact links keep working."
              }
            >
              <input
                className="input mono"
                id="team-slug"
                name="slug"
                autoComplete="off"
                required
                maxLength={40}
                defaultValue={team.values.slug ?? data.slug}
                autoCapitalize="none"
                spellCheck={false}
                {...refused("team-slug", team.errors.slug, "team-slug-hint")}
              />
            </Field>
            <Field
              id="team-default"
              label="Team default"
              error={team.errors.default_visibility}
              hint="New artifacts start here unless a member picks their own default."
            >
              <select
                className="select"
                name="default_visibility"
                id="team-default"
                defaultValue={team.values.default_visibility ?? data.teamDefault}
                {...refused("team-default", team.errors.default_visibility, "team-default-hint")}
              >
                {data.choices
                  .filter((choice) => choice.value === "private" || choice.value === "team")
                  .map((choice) => (
                    <option key={choice.value} value={choice.value}>
                      {choice.label} ({choice.hint})
                    </option>
                  ))}
              </select>
            </Field>
            <Button type="submit">Save team</Button>
          </form>
        ) : (
          <dl className="settings-facts">
            <dt>Name</dt>
            <dd>
              <strong>{data.name}</strong>
            </dd>
            <dt>Address</dt>
            <dd className="mono">/t/{data.slug}/</dd>
            <dt>Team default</dt>
            <dd>{data.teamDefault === "team" ? "Team" : "Private"}</dd>
          </dl>
        )}
      </Setting>
      <Setting id="leave" title="Leave team">
        {data.lastAdmin ? (
          <p>
            {data.members.length === 1
              ? "You’re the team’s only member, and a team needs an enabled admin. Invite someone, make them an admin, then you can leave."
              : "You’re the only admin. Make someone else an admin first."}
          </p>
        ) : (
          <div className="settings-stack">
            <p>
              You lose access to {data.name}’s artifacts at once, including your own. They stay in
              the team. Rejoining needs a new invitation.
              {data.lastTeam && " This is your only team, so leaving signs you out."}
            </p>
            <Confirm
              action={base + "/leave"}
              label="Leave team"
              title="Leave this team?"
              message={
                "You leave " +
                data.name +
                " at once." +
                (data.lastTeam ? " It’s your only team, so you’re signed out." : "") +
                " To come back, you need a new invitation from an admin."
              }
            />
          </div>
        )}
      </Setting>
    </>
  )
}
