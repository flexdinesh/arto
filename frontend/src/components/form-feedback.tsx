import { useEffect, useState } from "react"
import { Button } from "@/components/ui/button"
import { useFormResponse, type IssuedLink } from "@/form-response"
import { copyText } from "../../../internal/ui/static/js/clipboard.js"

export function Alert({ text }: { text: string }) {
  return text ? (
    <div className="flash flash--error" role="alert">
      <p className="flash__text">{text}</p>
    </div>
  ) : null
}

export function FieldError({ id, text }: { id: string; text?: string }) {
  return text ? (
    <p className="field__error" id={id + "-error"}>
      {text}
    </p>
  ) : null
}

// Marks the control id as refused and moves the focus to it, so its error is
// announced where it can be fixed.
export function refused(id: string, error?: string, describedBy?: string) {
  if (!error) return { "aria-describedby": describedBy }
  return {
    "aria-describedby": (describedBy ? describedBy + " " : "") + id + "-error",
    "aria-invalid": true,
    autoFocus: true,
  }
}

// A page's own answer to an action: why it was refused, or the link it made.
export function PageFeedback() {
  const { alert, link } = useFormResponse()
  return (
    <>
      <Alert text={alert} />
      {link && <NewLink link={link} />}
    </>
  )
}

const titles = {
  invite: "Invite link",
  "team-admin": "Admin invitation",
  password: "Set-password link",
}

function Purpose({ link }: { link: IssuedLink }) {
  const { kind, email, name, team, admin, created } = link
  if (kind === "password")
    return (
      <p>
        For <strong>{name}</strong> ({email}). Opening it lets them choose a new password, then
        signs them out everywhere else and disconnects their apps. Earlier set-password links for
        them no longer work.
      </p>
    )
  if (kind === "team-admin")
    return (
      <p>
        For <strong>{email}</strong>, to become a team admin of <strong>{team}</strong>.{" "}
        {created
          ? "The team stays pending until they accept."
          : "Earlier admin invitations for this team no longer work."}
      </p>
    )
  return (
    <p>
      For <strong>{email}</strong>, to join <strong>{team}</strong> as{" "}
      {admin ? "an admin" : "a member"}. Earlier invitations for this address no longer work.
    </p>
  )
}

function NewLink({ link }: { link: IssuedLink }) {
  const [copy, setCopy] = useState("Copy link")
  useEffect(() => {
    if (copy === "Copy link") return
    const timer = setTimeout(() => setCopy("Copy link"), 1800)
    return () => clearTimeout(timer)
  }, [copy])
  const expires = new Date(link.expiresAt)
  async function onCopy(button: HTMLElement) {
    try {
      await copyText(link.url, button)
      setCopy("Copied")
    } catch {
      setCopy("Copy failed")
    }
  }
  return (
    <section className="settings-section" aria-labelledby="new-link-heading">
      <header>
        <h2 id="new-link-heading">{titles[link.kind]}</h2>
        <Purpose link={link} />
      </header>
      <div className="settings-stack">
        <div className="flash flash--need" role="status">
          <p className="flash__text">Shown only once. Copy it now.</p>
        </div>
        <div className="field">
          <label className="field__label" htmlFor="new-link">
            Link
          </label>
          <div className="copy-row">
            <input
              className="input mono"
              id="new-link"
              value={link.url}
              readOnly
              spellCheck={false}
              autoComplete="off"
              onFocus={(event) => event.currentTarget.select()}
            />
            <Button
              type="button"
              className={copy === "Copied" ? "is-copied" : undefined}
              aria-live="polite"
              onClick={(event) => void onCopy(event.currentTarget)}
            >
              {copy}
            </Button>
          </div>
        </div>
        {link.kind !== "password" && (
          <p className="settings-note">
            Arto doesn’t email this link. Send it to them privately. It works only for an account
            signed in as <strong>{link.email}</strong>. Anyone can create a password account with
            any address, so make sure this address is theirs before you send it.
          </p>
        )}
        <p className="settings-note">
          Expires{" "}
          <time dateTime={link.expiresAt}>
            {expires.toLocaleString("en-GB", {
              dateStyle: "medium",
              timeStyle: "short",
              timeZone: "UTC",
            })}{" "}
            UTC
          </time>
          . Single use.
        </p>
      </div>
    </section>
  )
}
