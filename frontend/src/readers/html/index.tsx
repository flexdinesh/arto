import { copyText } from "../../../../internal/ui/static/js/clipboard.js"
import { memo, useEffect, useLayoutEffect, useRef, useState, type RefObject } from "react"
import { Format, Icon } from "@/components/icons"
import { Button } from "@/components/ui/button"
import { enhance } from "@/enhance"
import { connectFrame } from "./environment"

type Props = {
  id: string
  title: string
  explanationHtml: string
  focus: boolean
  about: boolean
  onAboutChange: (open: boolean) => void
  copyUrl: string
}

export function HTMLReader(props: Props) {
  // Only a single opaque post ID can select the server-authorized document.
  if (!/^[a-zA-Z0-9_-]+$/.test(props.id)) return <p role="alert">Artifact unavailable.</p>
  return <Artifact key={props.id} {...props} />
}

function Artifact({ id, title, explanationHtml, focus, about, onAboutChange, copyUrl }: Props) {
  const [reloadCount, setReloadCount] = useState(0)
  const trigger = useRef<HTMLButtonElement>(null)
  const panel = useRef<HTMLElement>(null)
  const wasOpen = useRef(about)
  const explanation = (
    <>
      <h2 className={focus ? "reader__title" : "inspector__title"}>{title}</h2>
      <Explanation html={explanationHtml} focus={focus} />
    </>
  )
  useLayoutEffect(() => {
    // Leave the default in-page inspector below the preview on small screens.
    if (about && (focus || !wasOpen.current)) panel.current?.focus()
    if (!about && wasOpen.current) trigger.current?.focus()
    wasOpen.current = about
  }, [about, focus])

  return (
    <div
      className={focus ? "artifact-page" : about ? "art art--panel" : "art"}
      data-explanation-open={about}
    >
      <div className={focus ? "artifact-page__main" : "art__main"} inert={focus && about}>
        <h1 className="visually-hidden">{title}</h1>
        {focus && (
          <Button variant="plain" className="skip-link" onClick={() => trigger.current?.focus()}>
            Skip to artifact options
          </Button>
        )}
        <iframe
          key={reloadCount}
          ref={connectFrame}
          className={focus ? "artifact-page__frame" : "art__frame"}
          data-artifact-frame=""
          title={title}
          sandbox="allow-scripts"
          referrerPolicy="no-referrer"
          allow="camera 'none'; microphone 'none'; geolocation 'none'; clipboard-read 'none'; clipboard-write 'none'; payment 'none'; fullscreen 'none'"
          src={"/_/artifacts/" + id}
        />
      </div>
      {!about &&
        (focus ? (
          <FocusMenu
            trigger={trigger}
            title={title}
            copyUrl={copyUrl}
            reload={() => setReloadCount((value) => value + 1)}
            explain={() => onAboutChange(true)}
          />
        ) : (
          <div className="artifact-menu">
            <Button ref={trigger} onClick={() => onAboutChange(true)}>
              <Icon name="file-text" small />
              About
            </Button>
          </div>
        ))}
      {about && (
        <aside
          ref={panel}
          tabIndex={-1}
          aria-label={focus ? "Explanation" : "About"}
          className={focus ? "artifact-explanation" : "inspector"}
          id="artifact-explanation"
          data-popup-open={focus ? "" : undefined}
          onKeyDown={(event) => {
            if (
              event.key !== "Escape" ||
              event.defaultPrevented ||
              document.querySelector("dialog[open]")
            )
              return
            event.preventDefault()
            onAboutChange(false)
          }}
        >
          {focus ? (
            <header className="artifact-explanation__head">
              <Button variant="quiet" onClick={() => onAboutChange(false)}>
                <Icon name="arrow-left" small />
                Back to artifact
              </Button>
            </header>
          ) : (
            <header className="inspector__tabs">
              About
              <Button variant="icon" aria-label="Close panel" onClick={() => onAboutChange(false)}>
                <Icon name="x" />
              </Button>
            </header>
          )}
          {focus ? explanation : <section className="inspector__sec">{explanation}</section>}
          {focus && copyUrl && <p className="artifact-explanation__link">{copyUrl}</p>}
        </aside>
      )}
    </div>
  )
}

// Only the sanitized Markdown explanation from Go belongs in the parent DOM.
const Explanation = memo(function Explanation({ html, focus }: { html: string; focus: boolean }) {
  const root = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (root.current) return enhance(root.current)
  }, [html])
  return (
    <div
      ref={root}
      className={focus ? "prose" : "prose inspector__prose"}
      dangerouslySetInnerHTML={{ __html: html }}
    />
  )
})

type OptionsProps = Pick<Props, "title" | "copyUrl"> & {
  reload: () => void
  explain: () => void
}

function FocusMenu({
  trigger,
  ...options
}: OptionsProps & { trigger: RefObject<HTMLButtonElement | null> }) {
  const [menu, setMenu] = useState(false)
  return (
    <div
      className="artifact-menu"
      onKeyDown={(event) => {
        if (event.key !== "Escape" || event.defaultPrevented || !menu) return
        event.preventDefault()
        setMenu(false)
        trigger.current?.focus()
      }}
    >
      <Button
        ref={trigger}
        variant="plain"
        className="artifact-menu__toggle"
        aria-label="Arto artifact options"
        aria-expanded={menu}
        onClick={() => setMenu(!menu)}
      >
        <svg className="wordmark__mark" viewBox="0 0 32 32" aria-hidden="true">
          <rect className="wordmark__stem" x="21" y="5" width="9" height="22" />
          <circle className="wordmark__bowl" cx="13" cy="16" r="11" />
        </svg>
        <span>Arto</span>
      </Button>
      {menu && <Options {...options} />}
    </div>
  )
}

function Options({ title, copyUrl, reload, explain }: OptionsProps) {
  const [status, setStatus] = useState("")
  async function copy() {
    try {
      await copyText(copyUrl, document.activeElement ?? undefined)
      setStatus("Link copied.")
    } catch {
      setStatus("Select the link in the explanation to copy it.")
    }
  }
  return (
    <div className="artifact-menu__panel" data-popup-open="">
      <div className="artifact-menu__head">
        <Format format="html" />
        <p className="artifact-menu__title">{title}</p>
      </div>
      <nav className="artifact-menu__actions" aria-label="Artifact">
        <Button
          variant="quiet"
          onClick={() => {
            reload()
            setStatus("Artifact reloaded.")
          }}
        >
          <Icon name="rotate-cw" small />
          Reload
        </Button>
        <Button variant="quiet" onClick={explain}>
          <Icon name="file-text" small />
          Read explanation
        </Button>
        {copyUrl && (
          <Button variant="quiet" onClick={copy}>
            <Icon name="link" small />
            Copy link
          </Button>
        )}
      </nav>
      <div className="artifact-menu__theme">
        Theme
        <div className="theme-switch" role="group" aria-label="Color theme" data-theme-switch="">
          {[
            { label: "System", icon: "monitor" },
            { label: "Light", icon: "sun" },
            { label: "Dark", icon: "moon" },
          ].map(({ label, icon }) => (
            <Button
              key={label}
              variant="plain"
              className="theme-switch__btn"
              title={label}
              aria-label={label}
              data-theme-set={label.toLowerCase()}
              aria-pressed={(document.documentElement.dataset.theme ?? "system") === label.toLowerCase()}
            >
              <Icon name={icon} />
            </Button>
          ))}
        </div>
      </div>
      <p role="status" className="artifact-menu__status">
        {status}
      </p>
    </div>
  )
}
