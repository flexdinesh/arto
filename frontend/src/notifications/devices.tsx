import { useRef } from "react"
import { Button } from "@/components/ui/button"
import type { PushDevice } from "./schema"

export function Devices({ devices }: { devices: PushDevice[] }) {
  return (
    <section className="settings-list" aria-labelledby="devices-heading">
      <header>
        <h2 id="devices-heading">Your devices</h2>
        <p>Notifications stop when you sign out of that device.</p>
      </header>
      {devices.length ? (
        <ul className="item-list">
          {devices.map((device) => (
            <Device key={device.id} device={device} />
          ))}
        </ul>
      ) : (
        <p>No devices get notifications yet.</p>
      )}
    </section>
  )
}

const date = new Intl.DateTimeFormat("en-GB", { dateStyle: "medium", timeZone: "UTC" })

function Fact({ label, value }: { label: string; value?: string }) {
  return (
    <div>
      <dt className="ui-label">{label}</dt>
      <dd>
        {value ? (
          <time dateTime={value} title={new Date(value).toUTCString()}>
            {date.format(new Date(value))}
          </time>
        ) : (
          "never"
        )}
      </dd>
    </div>
  )
}

function Device({ device }: { device: PushDevice }) {
  const dialog = useRef<HTMLDialogElement>(null)
  const title = "remove-" + device.id
  return (
    <li className="item-list__item">
      <p className="item-list__head">
        <span className="item-list__name">{device.label}</span>
        {device.current && <span className="status status--plain">This device</span>}
      </p>
      <dl className="item-list__meta">
        <Fact label="Added" value={device.createdAt} />
        <Fact label="Last delivered" value={device.lastSuccessAt} />
      </dl>
      <div className="item-list__action">
        <Button
          aria-label={"Remove " + device.label}
          className="btn--danger-quiet btn--sm"
          onClick={() => dialog.current?.showModal()}
        >
          Remove
        </Button>
        <dialog
          ref={dialog}
          className="confirm"
          aria-labelledby={title}
          aria-describedby={title + "-message"}
        >
          <form method="post" action={"/settings/notifications/devices/" + device.id + "/remove"}>
            <div className="confirm__body">
              <h2 className="confirm__title" id={title}>
                Remove this device?
              </h2>
              <p className="confirm__message" id={title + "-message"}>
                {device.label} will stop getting notifications. Turn them on again from that device.
              </p>
            </div>
            <div className="confirm__actions">
              <Button type="button" onClick={() => dialog.current?.close()}>
                Cancel
              </Button>
              <Button className="btn--danger" type="submit">
                Remove device
              </Button>
            </div>
          </form>
        </dialog>
      </div>
    </li>
  )
}
