import { type Session, useData, useSession } from "@/api/client"
import { Load } from "@/components/common"
import { SectionSkeleton } from "@/components/skeletons"
import { Section } from "@/components/section"
import { Button } from "@/components/ui/button"
import { stringifySearch } from "@/urls"
import { Devices } from "./devices"
import { PushControls } from "./push"
import { type LocalNotifications, notificationSettings } from "./schema"

export function NotificationsPage({ notice }: { notice?: string }) {
  const session = useSession()
  return (
    <Load query={session} fallback={<SectionSkeleton />}>
      {(s) => <Settings session={s} notice={notice} />}
    </Load>
  )
}

function Settings({ session, notice }: { session: Session; notice?: string }) {
  const path = "/_/api/v1/settings/notifications" + stringifySearch({ notice })
  const query = useData(session, path, notificationSettings, "form")
  return (
    <Load query={query} fallback={<Section session={session} area="settings" />}>
      {(data) => (
        <Section session={session} area="settings" title="Notifications">
          {data.mode === "local" ? (
            <Desktop state={data} check={query.refetch} />
          ) : (
            <>
              {data.notice && (
                <div className="flash" role="status">
                  <p className="flash__text">{data.notice}</p>
                </div>
              )}
              <section className="settings-section" aria-labelledby="device-heading">
                <header>
                  <h2 id="device-heading">This device</h2>
                  <p>
                    {session.teamsEnabled
                      ? "Get a notification when one of your agents publishes, or when a teammate publishes in one of your teams. Turn it on for each phone or computer you want it on. Choose which teams notify you in each team’s settings."
                      : "Get a notification when one of your agents publishes an artifact. Turn it on for each phone or computer you want it on."}
                  </p>
                </header>
                <PushControls session={session} settings={data} refresh={query.refetch} />
              </section>
              <Devices devices={data.devices} />
            </>
          )}
        </Section>
      )}
    </Load>
  )
}

const tones = {
  "": "status",
  ok: "status status--ok",
  idle: "status status--idle",
  info: "status status--info",
  bad: "status status--bad",
}

function Desktop({ state, check }: { state: LocalNotifications; check: () => void }) {
  return (
    <section className="settings-section" aria-labelledby="device-heading">
      <header>
        <h2 id="device-heading">This device</h2>
        {state.available && (
          <p>
            Get a notification the first time an agent publishes an artifact, even after you quit
            Arto.
          </p>
        )}
      </header>
      {state.available ? (
        <div className="settings-stack">
          <p role="status">
            <span className={tones[state.tone]}>{state.label}</span>
          </p>
          {state.help && <p>{state.help}</p>}
          <form className="settings-actions" method="post" action="/settings/notifications">
            {state.enable && (
              <Button type="submit" variant="primary" name="action" value="enable">
                Turn on notifications
              </Button>
            )}
            {state.disable && (
              <Button type="submit" variant="quiet" name="action" value="disable">
                Turn off notifications
              </Button>
            )}
            {state.checkAgain && (
              <Button type="button" variant="quiet" onClick={() => check()}>
                Check again
              </Button>
            )}
          </form>
        </div>
      ) : (
        <p>Desktop notifications are unavailable in this installation.</p>
      )}
    </section>
  )
}
