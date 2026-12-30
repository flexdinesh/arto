import { useRef, useState, type MouseEvent, type ReactNode } from "react"
import { Icon } from "@/components/icons"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Button } from "@/components/ui/button"
import { selectedBytes, type CopyRange, type Position } from "./io"
import { allLevels, labels } from "./view"
import type { TextInfo } from "./schema"

export type Jump = (position: Position, event?: MouseEvent<HTMLAnchorElement>) => void
type Props = {
  file: TextInfo
  wrap: boolean
  setWrap: (value: boolean) => void
  filter: (levels: number) => void
  find: (query: string, caseSensitive: boolean, ordinal: number, repeat?: boolean) => void
  clearFind: () => void
  ordinal: number
  total: number
  searching: boolean
  link: (position: Position) => string
  jump: Jump
  copy: (range?: CopyRange) => void
  selection: () => ReturnType<typeof selectedBytes>
  context?: () => void
  empty: boolean
  reset: () => void
}

export function Tools({
  file,
  wrap,
  setWrap,
  filter,
  find,
  clearFind,
  ordinal,
  total,
  searching,
  link,
  jump,
  copy,
  selection,
  context,
  empty,
  reset,
}: Props) {
  const log = file.format === "log"
  const [open, setOpen] = useState("")
  const [levels, setLevels] = useState(allLevels)
  const [query, setQuery] = useState("")
  const [sensitive, setSensitive] = useState(false)
  const input = useRef<HTMLInputElement>(null)
  const saved = useRef<ReturnType<typeof selection>>(undefined)
  const numeric = {
    type: "number",
    className: "input text-file__line-field",
    min: 1,
    max: file.lines,
  }
  function tool(label: string, icon: string, children: ReactNode, more = false) {
    const preserve = more && !log
    return (
      <div className="pick">
        <Popover
          open={open === label}
          onOpenChange={(next) =>
            setOpen((current) => (next ? label : current === label ? "" : current))
          }
        >
          <PopoverTrigger
            className={more ? "icon-btn" : "btn btn--quiet"}
            aria-label={label}
            title={label}
            onPointerDown={() => {
              if (preserve) saved.current = selection()
            }}
            onKeyDown={() => {
              if (preserve) saved.current = selection()
            }}
            onMouseDown={(event) => {
              if (preserve) event.preventDefault()
            }}
          >
            <Icon name={icon} small={!more} />
            {!more && <span className="file-tools__label">{label}</span>}
          </PopoverTrigger>
          <PopoverContent
            aria-label={label}
            initialFocus={label === "Find" ? input : undefined}
            className={
              more
                ? "file-panel menu"
                : label === "Find"
                  ? "file-panel file-panel--find"
                  : "file-panel"
            }
          >
            {children}
          </PopoverContent>
        </Popover>
      </div>
    )
  }
  function anchor(position: Position, icon: string, label: string) {
    return (
      <a
        className="menu__item"
        href={link(position)}
        onClick={(event) => {
          setOpen("")
          jump(position, event)
        }}
      >
        <Icon name={icon} small />
        {label}
      </a>
    )
  }
  function item(label: string, icon: string, action: () => void, disabled = false) {
    return (
      <Button
        variant="plain"
        className="menu__item"
        disabled={disabled}
        onClick={() => {
          setOpen("")
          action()
        }}
      >
        <Icon name={icon} small />
        {label}
      </Button>
    )
  }
  return (
    <div className="text-file__tools">
      <p className="file-tools__facts">
        {file.lines.toLocaleString("en")} {file.lines === 1 ? "line" : "lines"} ·{" "}
        {file.sizeBytes.toLocaleString("en")} {file.sizeBytes === 1 ? "byte" : "bytes"}
      </p>
      <div className="file-tools">
        {log &&
          tool(
            "Levels",
            "filter",
            <form
              className="file-panel__group"
              onSubmit={(event) => {
                event.preventDefault()
                setOpen("")
                filter(levels)
              }}
            >
              <fieldset>
                <legend className="visually-hidden">Log levels</legend>
                {labels.map((label, id) => (
                  <label key={label} className="text-file__toggle">
                    <input
                      type="checkbox"
                      checked={Boolean(levels & (1 << id))}
                      onChange={() => setLevels(levels ^ (1 << id))}
                    />
                    {label}
                    {file.logCounts && (
                      <span className="file-panel__count">
                        {file.logCounts[id]?.toLocaleString("en")}
                      </span>
                    )}
                  </label>
                ))}
              </fieldset>
              <Button type="submit">Apply levels</Button>
            </form>,
          )}
        {tool(
          "Find",
          "search",
          <form
            className="file-panel__group"
            autoComplete="off"
            onSubmit={(event) => {
              event.preventDefault()
              find(query, sensitive, 1)
            }}
          >
            <div className="file-panel__row">
              <label className="text-file__query">
                <span className="visually-hidden">Find in file</span>
                <input
                  className="input"
                  ref={input}
                  type="search"
                  placeholder="Find in file"
                  maxLength={512}
                  required
                  value={query}
                  onChange={(event) => {
                    setQuery(event.target.value)
                    clearFind()
                  }}
                />
              </label>
              <Button type="submit">Find</Button>
            </div>
            <div className="file-panel__row">
              <label className="text-file__toggle">
                <input
                  type="checkbox"
                  checked={sensitive}
                  onChange={() => {
                    setSensitive(!sensitive)
                    clearFind()
                    if (query && (searching || ordinal)) find(query, !sensitive, 1, true)
                  }}
                />
                Match case
              </label>
              <Button
                variant="icon"
                aria-label="Previous match"
                disabled={total <= 1}
                onClick={() => find(query, sensitive, ordinal <= 1 ? total : ordinal - 1)}
              >
                <Icon name="arrow-up" />
              </Button>
              <Button
                variant="icon"
                aria-label="Next match"
                disabled={total <= 1}
                onClick={() => find(query, sensitive, ordinal >= total ? 1 : ordinal + 1)}
              >
                <Icon name="arrow-down" />
              </Button>
            </div>
          </form>,
        )}
        {tool(
          "More file tools",
          "ellipsis",
          <>
            <form
              className="file-panel__group"
              onSubmit={(event) => {
                event.preventDefault()
                setOpen("")
                jump({ line: Number(new FormData(event.currentTarget).get("line")) })
              }}
            >
              <div className="file-panel__row">
                <label>
                  Go to line <input {...numeric} name="line" inputMode="numeric" required />
                </label>
                <Button type="submit">Go</Button>
              </div>
            </form>
            {log && (
              <>
                {anchor({ line: 1 }, "arrow-up", "Jump to start")}
                {anchor({ tail: 1 }, "arrow-down", "Jump to end")}
              </>
            )}
            <hr className="menu__rule" />
            <div className="file-panel__group">
              <label className="text-file__toggle">
                <input type="checkbox" checked={wrap} onChange={() => setWrap(!wrap)} />
                Wrap lines
              </label>
            </div>
            {log ? (
              <>
                <hr className="menu__rule" />
                <form
                  className="file-panel__group"
                  onSubmit={(event) => {
                    event.preventDefault()
                    const form = new FormData(event.currentTarget)
                    const first = Number(form.get("first"))
                    setOpen("")
                    copy({ first, last: Number(form.get("last") || first) })
                  }}
                >
                  <div className="file-panel__row">
                    <label>
                      Copy lines <input {...numeric} name="first" inputMode="numeric" required />
                    </label>
                    <label>
                      to <input {...numeric} name="last" inputMode="numeric" />
                    </label>
                    <Button type="submit">Copy</Button>
                  </div>
                </form>
                <hr className="menu__rule" />
                {context && item("Show context", "list", context, empty)}
                {item("Reset view", "rotate-cw", reset)}
              </>
            ) : (
              <>
                {item("Copy selection", "copy", () => copy(selection() ?? saved.current))}
                {item("Copy all", "copy", () => copy({ start: 0, end: file.sizeBytes }))}
              </>
            )}
          </>,
          true,
        )}
      </div>
    </div>
  )
}
