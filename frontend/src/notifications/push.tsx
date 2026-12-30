import { useMutation, useQuery } from "@tanstack/react-query"
import { RequestError, type Session } from "@/api/client"
import { Button } from "@/components/ui/button"
import { currentState, type PushAction, PushError, updatePush } from "./browser"
import type { PushNotifications } from "./schema"

type Props = {
  session: Session
  settings: PushNotifications
  refresh: () => Promise<unknown>
}

export function PushControls({ session, settings, refresh }: Props) {
  const current = settings.devices.some((device) => device.current)
  const browser = useQuery({
    queryKey: [session.userId, session.teamId, "push-state", current],
    queryFn: () => currentState(current),
    networkMode: "always",
  })
  const mutation = useMutation({
    mutationFn: (action: PushAction) => updatePush(action, settings.publicKey),
    onSettled: async (message, error, action) => {
      if (error instanceof RequestError || (action === "test" && !error)) return
      if (message === "") {
        await browser.refetch()
        return
      }
      await Promise.all([refresh(), browser.refetch()])
    },
  })
  const state = browser.isError ? "unsupported" : browser.data
  const busy = mutation.isPending
  return (
    <div className="settings-stack" aria-busy={busy || !state}>
      {mutation.isError && (
        <div className="flash flash--error" role="alert">
          <p className="flash__text">
            {mutation.error instanceof PushError
              ? mutation.error.message
              : "Couldn’t update notifications. Reload the page and try again."}
          </p>
        </div>
      )}
      {mutation.data && (
        <div className="flash" role="status">
          <p className="flash__text">{mutation.data}</p>
        </div>
      )}
      {!state && (
        <div role="status">
          <span className="visually-hidden">Checking this device</span>
          <span className="skeleton-box w-full p-3" />
        </div>
      )}
      {state === "blocked" && (
        <>
          <p>
            <span className="status status--bad">Blocked</span>
          </p>
          <p>
            Notifications are blocked for this site. Allow them in your browser’s site settings,
            then reload this page.
          </p>
        </>
      )}
      {state === "unsupported" && (
        <>
          <p>
            <span className="status status--idle">Unavailable</span>
          </p>
          <p>This browser can’t receive notifications.</p>
        </>
      )}
      {state === "install" && (
        <>
          <p>
            <span className="status status--idle">Off</span>
          </p>
          <p>
            On iPhone and iPad, add {settings.siteName} to your Home Screen first. Tap Share, then
            Add to Home Screen. Open {settings.siteName} from there and sign in.
          </p>
        </>
      )}
      {state === "off" && (
        <>
          <p>
            <span className="status status--idle">Off</span>
          </p>
          <Button
            variant="primary"
            disabled={busy}
            onClick={() => mutation.mutate({ permission: Notification.requestPermission() })}
          >
            Turn on notifications
          </Button>
        </>
      )}
      {state === "on" && (
        <>
          <p>
            <span className="status status--ok">On</span>
          </p>
          <div className="settings-actions">
            <Button disabled={busy} onClick={() => mutation.mutate("test")}>
              Send test notification
            </Button>
            <Button variant="quiet" disabled={busy} onClick={() => mutation.mutate("disable")}>
              Turn off
            </Button>
          </div>
        </>
      )}
    </div>
  )
}
