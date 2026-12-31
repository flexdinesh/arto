import { useLayoutEffect, useRef } from "react"
import type { Artifact, Session } from "@/api/client"
import { Icon } from "@/components/icons"
import { Button } from "@/components/ui/button"
import { Popover, PopoverTrigger, PopoverContent } from "@/components/ui/popover"
import { stringifySearch, type Reading } from "@/urls"

function actionURL(id: string, suffix: string, from: Reading["from"]) {
  return "/p/" + id + "/" + suffix + stringifySearch({ from })
}

type Props = {
  artifact: Artifact
  session: Session
  from: Reading["from"]
  group?: string
  panel: Reading["panel"]
}
type Option = { value: string; label: string; icon?: string; hint: string }

export function teamName(session: Session) {
  return session.teams.find((team) => team.id === session.teamId)?.name || "your team"
}

export function Pickers(props: Props) {
  const { artifact, session } = props
  if (!artifact.canEdit) return null
  const team = teamName(session)
  const visibility: Option[] = [
    { value: "private", label: "Private", icon: "lock", hint: "Only you can open it." },
  ]
  if (session.teamsEnabled)
    visibility.push({
      value: "team",
      label: "Team",
      icon: "users",
      hint: "Members of " + team + " can open it while it’s published.",
    })
  visibility.push({
    value: "link",
    label: "Unlisted",
    icon: "link",
    hint:
      "Anyone with the link can open it while it’s published. " +
      (session.teamsEnabled
        ? "Also listed in " + team + "’s library."
        : "Not listed or searchable."),
  })
  const status = [
    {
      value: "published",
      label: "Published",
      hint: session.local ? "Mark it ready to read in your library." : "Ready. It can be shared.",
    },
    {
      value: "draft",
      label: "Draft",
      hint: session.local ? "Keep it as a work in progress." : "Not ready. It can’t be shared yet.",
    },
  ]
  return (
    <>
      {!session.local && (
        <Picker {...props} name="visibility" label="Visibility" options={visibility} />
      )}
      <Picker {...props} name="status" label="Status" options={status} />
    </>
  )
}

function Picker({
  artifact,
  from,
  panel,
  group,
  name,
  label,
  options,
}: Props & {
  name: "status" | "visibility"
  label: string
  options: Option[]
}) {
  const current = options.find(({ value }) => value === artifact[name])
  if (!current) return null
  return (
    <div className={name === "status" ? "pick pick--end" : "pick"}>
      <Popover>
        <PopoverTrigger className="btn pick__toggle" aria-label={label + ": " + current.label}>
          {current.icon ? (
            <Icon name={current.icon} small />
          ) : (
            <span
              className={
                current.value === "published"
                  ? "pick__marker pick__marker--ok"
                  : "pick__marker pick__marker--idle"
              }
            />
          )}
          {current.label}
          <Icon name="chevron-down" small />
        </PopoverTrigger>
        <PopoverContent aria-label={label}>
          {options.map((option) => (
            <form
              key={option.value}
              className="pick__form"
              method="post"
              action={actionURL(artifact.id, name, from)}
            >
              <input type="hidden" name={name} value={option.value} />
              {group && <input type="hidden" name="group" value={group} />}
              {panel && <input type="hidden" name="panel" value={panel} />}
              <Button
                variant="plain"
                className="pick__option"
                type="submit"
                disabled={option === current}
                aria-current={option === current || undefined}
              >
                {option.icon && <Icon name={option.icon} small />}
                <span className="pick__label">{option.label}</span>
                <span className="pick__hint">{option.hint}</span>
                {option === current && <Icon name="check" small className="pick__check" />}
              </Button>
            </form>
          ))}
        </PopoverContent>
      </Popover>
    </div>
  )
}

// Archiving is undone from its notice, so it asks nothing first.
export function ArchiveForm({
  artifact,
  from,
  className,
  small,
}: {
  artifact: Artifact
  from: Reading["from"]
  className?: string
  small?: boolean
}) {
  if (!artifact.canDelete) return null
  const archived = !!artifact.archivedAt
  return (
    <form method="post" action={actionURL(artifact.id, "archive", from)}>
      <input type="hidden" name="archived" value={archived ? "0" : "1"} />
      <Button variant={small ? "default" : "plain"} type="submit" className={className}>
        {!small && <Icon name="archive" small />}
        {archived ? "Unarchive" : "Archive"}
      </Button>
    </form>
  )
}

export function DeleteDialog({
  artifact,
  from,
  local,
  onClose,
}: {
  artifact: Artifact
  from: Reading["from"]
  local: boolean
  onClose: () => void
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  useLayoutEffect(() => {
    dialog.current?.showModal()
  }, [])
  if (!artifact.canDelete) return null
  return (
    <dialog
      ref={dialog}
      className="confirm"
      aria-labelledby="confirm-title"
      aria-describedby="confirm-message"
      onClose={onClose}
    >
      <form method="post" action={actionURL(artifact.id, "delete", from)}>
        <div className="confirm__body">
          <h2 className="confirm__title" id="confirm-title">
            Delete this artifact?
          </h2>
          <p className="confirm__message" id="confirm-message">
            “{artifact.title}” and{" "}
            {artifact.version === 1 ? "its revision" : "all " + artifact.version + " revisions"}{" "}
            will be permanently deleted.
            {!local && artifact.visibility !== "private" && " Its link will stop working."}
          </p>
        </div>
        <div className="confirm__actions">
          <Button type="button" onClick={() => dialog.current?.close()}>
            Cancel
          </Button>
          <Button type="submit" className="btn--danger">
            Delete artifact
          </Button>
        </div>
      </form>
    </dialog>
  )
}
