import { useEffect, useRef, useState } from "react"
import { Icon } from "@/components/icons"
import { Button } from "@/components/ui/button"
import { Popover, PopoverTrigger, PopoverContent } from "@/components/ui/popover"
import { Link } from "@tanstack/react-router"
import { groupSearchFor } from "./navigation"
import type { Change } from "./forms"
import type { Page } from "./schema"

export const accessLabels = { team: "Team", link: "Unlisted", private: "Private" }
const sorts: Page["sort"][] = ["updated", "created", "published", "title"]
export const sortLabels = {
  updated: "Updated",
  title: "Title",
  created: "Created",
  published: "Published",
}

export function GroupTools({ group: g, local }: { group: Page; local: boolean }) {
  const access = (
    <>
      <Icon
        name={g.visibility === "private" ? "lock" : g.visibility === "team" ? "users" : "link"}
        small
      />
      <span className="group-tool-label">{accessLabels[g.visibility]}</span>
    </>
  )
  return (
    <>
      {!local &&
        (g.canShare ? (
          <Link
            className="btn btn--quiet"
            to={g.path}
            search={groupSearchFor(g, "access")}
            aria-label={"Access: " + accessLabels[g.visibility]}
          >
            {access}
          </Link>
        ) : (
          <span className="status status--plain">{access}</span>
        ))}
      {g.kind === "collection" && g.items.length > 0 && (
        <div className="pick pick--end">
          <Popover>
            <PopoverTrigger className="icon-btn" aria-label={"Sort by " + g.sort}>
              <Icon name="arrow-up-down" />
            </PopoverTrigger>
            <PopoverContent aria-label="Sort by">
              {sorts.map((value) => (
                <Link
                  className="pick__option"
                  to={g.path}
                  search={groupSearchFor(g, undefined, value)}
                  activeOptions={{ exact: true }}
                  key={value}
                  aria-current={value === g.sort ? "page" : undefined}
                >
                  <span className="pick__label">{sortLabels[value]}</span>
                  {value === g.sort && <Icon name="check" small />}
                </Link>
              ))}
            </PopoverContent>
          </Popover>
        </div>
      )}
      <Link
        aria-label="Add artifacts"
        className="btn"
        to={g.path}
        search={groupSearchFor(g, "add")}
      >
        <Icon name="plus" />
        <span className="group-tool-label">Add</span>
      </Link>
    </>
  )
}

export function More({ group: g, change, local }: { group: Page; change: Change; local: boolean }) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [menu, setMenu] = useState(false)
  const [copy, setCopy] = useState("Copy link")
  useEffect(() => {
    if (copy === "Copy link") return
    const timer = setTimeout(() => setCopy("Copy link"), 1800)
    return () => clearTimeout(timer)
  }, [copy])
  async function copyLink() {
    try {
      await navigator.clipboard.writeText(new URL(g.path, location.href).href)
      setCopy("Link copied")
    } catch {
      setCopy("Couldn’t copy link")
    }
  }
  return (
    <>
      <div className="pick pick--end">
        <Popover open={menu} onOpenChange={setMenu}>
          <PopoverTrigger className="icon-btn" aria-label="More actions">
            <Icon name="ellipsis" />
          </PopoverTrigger>
          <PopoverContent aria-label="More actions">
            {!local && g.visibility !== "private" && (
              <Button variant="plain" className="menu__item" onClick={copyLink}>
                <Icon name="link" small />
                <span aria-live="polite">{copy}</span>
              </Button>
            )}
            <Link className="menu__item" to={g.path} search={groupSearchFor(g, "edit")}>
              <Icon name="file-text" small />
              Edit {g.kind}
            </Link>
            {g.canDelete && (
              <>
                <hr className="menu__rule" />
                <Button
                  variant="plain"
                  className="menu__item menu__item--danger"
                  disabled={change.disabled}
                  onClick={() => {
                    setMenu(false)
                    dialog.current?.showModal()
                  }}
                >
                  <Icon name="trash-2" small />
                  Delete {g.kind}…
                </Button>
              </>
            )}
          </PopoverContent>
        </Popover>
      </div>
      {g.canDelete && (
        <dialog
          className="confirm"
          ref={dialog}
          aria-labelledby="confirm-title"
          aria-describedby="confirm-message"
        >
          <div className="confirm__body">
            <h2 className="confirm__title" id="confirm-title">
              Delete this {g.kind}?
            </h2>
            <p className="confirm__message" id="confirm-message">
              All artifacts will stay in the library.
            </p>
          </div>
          <div className="confirm__actions">
            <Button onClick={() => dialog.current?.close()}>Cancel</Button>
            <Button
              className="btn--danger"
              disabled={change.disabled}
              onClick={() => {
                dialog.current?.close()
                change.submit({ action: "delete" })
              }}
            >
              Delete {g.kind}
            </Button>
          </div>
        </dialog>
      )}
    </>
  )
}

export function Access({ group: g, change, team }: { group: Page; change: Change; team?: string }) {
  return (
    <form
      className="group-form"
      onSubmit={(event) => {
        event.preventDefault()
        const fields = new FormData(event.currentTarget)
        change.submit({
          action: "access",
          visibility: String(fields.get("visibility")),
          all: fields.has("all") ? "1" : "",
        })
      }}
    >
      <label className="field">
        <span className="field__label">Access</span>
        <select className="select" name="visibility" defaultValue={g.visibility}>
          <option value="private">Private (only you)</option>
          {team && <option value="team">Team (members of {team})</option>}
          <option value="link">Unlisted (anyone with the link)</option>
        </select>
      </label>
      {g.count > 0 && (
        <div>
          <label className="check">
            <input type="checkbox" name="all" aria-describedby="apply-hint" />
            <span>
              Apply to all {g.count} {g.count === 1 ? "artifact" : "artifacts"}
            </span>
          </label>
          <p className="field__hint" id="apply-hint">
            Changes access everywhere these artifacts appear. Only authors can change access. Drafts
            stay drafts.
          </p>
        </div>
      )}
      <div className="group-actions">
        <Button type="submit" variant="primary" disabled={change.disabled}>
          Save access
        </Button>
        <Link className="btn btn--quiet" to={g.path} search={groupSearchFor(g)}>
          Cancel
        </Link>
      </div>
    </form>
  )
}
