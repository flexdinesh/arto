import { useId, useRef, useState, type ReactNode, type Ref } from "react"
import { Icon } from "@/components/icons"
import { Button } from "@/components/ui/button"
import { Popover, PopoverTrigger, PopoverContent } from "@/components/ui/popover"
import type { Criteria } from "./worker"
import type { Page } from "./schema"

export function letter(column: number) {
  let text = ""
  for (let n = column + 1; n > 0; n = Math.floor((n - 1) / 26))
    text = String.fromCharCode(65 + ((n - 1) % 26)) + text
  return text
}

type ToolProps = {
  label: string
  icon: string
  ref?: Ref<HTMLButtonElement>
  children: ReactNode
  open: boolean
  setOpen: (next: boolean) => void
}
function Tool({ label, icon, ref, children, open, setOpen }: ToolProps) {
  const more = icon === "ellipsis"
  return (
    <div className="pick">
      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger
          ref={ref}
          className={more ? "icon-btn" : "btn btn--quiet"}
          title={label}
          aria-label={label}
        >
          <Icon name={icon} small={!more} />
          {!more && <span className="file-tools__label">{label}</span>}
        </PopoverTrigger>
        <PopoverContent
          className={
            more
              ? "file-panel menu"
              : icon === "search"
                ? "file-panel file-panel--find"
                : "file-panel"
          }
          aria-label={label}
        >
          {children}
        </PopoverContent>
      </Popover>
    </div>
  )
}

function ColumnForm({
  columns,
  column,
  children,
  submit,
}: {
  columns: number
  column?: number
  children: ReactNode
  submit: (index: number, data: FormData) => void
}) {
  const [error, setError] = useState("")
  const id = useId()
  const field = useRef<HTMLInputElement>(null)
  return (
    <form
      className="file-panel__group"
      onSubmit={(event) => {
        event.preventDefault()
        const data = new FormData(event.currentTarget)
        const name = String(data.get("column")).trim().toUpperCase()
        const index = /^[A-Z]{1,8}$/.test(name)
          ? [...name].reduce((n, c) => n * 26 + c.charCodeAt(0) - 64, 0) - 1
          : -1
        if (index < 0 || index >= columns) {
          setError("Enter a column from A to " + letter(columns - 1) + ".")
          field.current?.focus()
          return
        }
        submit(index, data)
      }}
    >
      <label>
        Column
        <input
          ref={field}
          name="column"
          className="input csv-file__column-field"
          placeholder="A"
          autoComplete="off"
          autoCapitalize="characters"
          maxLength={8}
          required
          defaultValue={column === undefined ? "" : letter(column)}
          aria-invalid={!!error}
          aria-describedby={error ? id : undefined}
          onChange={() => setError("")}
        />
      </label>
      {error && (
        <span role="alert" id={id}>
          {error}
        </span>
      )}
      {children}
    </form>
  )
}

type Props = {
  criteria: Criteria
  page: Page
  busy: boolean
  apply: (next: Criteria) => void
}

export function Toolbar({ criteria, page, busy, apply }: Props) {
  const { filters, sort, find, hasHeader } = criteria
  const [open, setOpen] = useState("")

  const filterButton = useRef<HTMLButtonElement>(null)
  const findButton = useRef<HTMLButtonElement>(null)
  function change(changes: Partial<Criteria>) {
    if (busy) return
    setOpen("")
    apply({ ...criteria, ...changes })
  }

  function toggle(name: string) {
    return {
      open: open === name,
      setOpen: (next: boolean) =>
        setOpen((current) => (next ? name : current === name ? "" : current)),
    }
  }

  return (
    <>
      <div className="text-file__tools">
        <p className="file-tools__facts" role="status">
          {page.matched.toLocaleString()} of {page.total.toLocaleString()} data rows ·{" "}
          {hasHeader ? "First record as header" : "No header"}
          {sort && (
            <>
              {" "}
              · Sorted by {letter(sort.column)} · {sort.mode} ·{" "}
              {sort.direction === "asc" ? "ascending" : "descending"}
            </>
          )}
        </p>
        <div className="file-tools">
          {(find || filters.length > 0 || sort) && (
            <Button
              variant="quiet"
              disabled={busy}
              onClick={() => {
                findButton.current?.focus()
                change({ filters: [], sort: null, find: "" })
              }}
            >
              Clear all
            </Button>
          )}
          <Tool label="Filter" icon="filter" ref={filterButton} {...toggle("filter")}>
            <ColumnForm
              columns={page.columns}
              submit={(column, data) => {
                const query = String(data.get("query") ?? "")
                const next = filters.filter((item) => item.column !== column)
                if (query) next.push({ column, query })
                change({ filters: next })
              }}
            >
              <label>
                Contains
                <input name="query" className="input" maxLength={512} autoComplete="off" />
              </label>
              <Button type="submit" disabled={busy}>
                Apply filter
              </Button>
            </ColumnForm>
          </Tool>
          <Tool label="Sort" icon="arrow-up-down" {...toggle("sort")}>
            <ColumnForm
              columns={page.columns}
              column={sort?.column}
              submit={(column, data) =>
                change({
                  sort: {
                    column,
                    mode: data.get("mode") === "numeric" ? "numeric" : "text",
                    direction: data.get("direction") === "desc" ? "desc" : "asc",
                  },
                })
              }
            >
              <label>
                Values
                <select name="mode" className="input" defaultValue={sort?.mode}>
                  <option value="text">Text</option>
                  <option value="numeric">Numeric</option>
                </select>
              </label>
              <label>
                Order
                <select name="direction" className="input" defaultValue={sort?.direction}>
                  <option value="asc">Ascending</option>
                  <option value="desc">Descending</option>
                </select>
              </label>
              <Button type="submit" disabled={busy}>
                Apply sort
              </Button>
            </ColumnForm>
          </Tool>
          <Tool label="Find" icon="search" ref={findButton} {...toggle("find")}>
            <form
              className="file-panel__group"
              onSubmit={(event) => {
                event.preventDefault()
                change({ find: String(new FormData(event.currentTarget).get("query") ?? "") })
              }}
            >
              <div className="file-panel__row">
                <label className="text-file__query">
                  <span className="visually-hidden">Find in sheet</span>
                  <input
                    type="search"
                    defaultValue={find}
                    name="query"
                    className="input"
                    placeholder="Find in sheet"
                    maxLength={512}
                    autoComplete="off"
                  />
                </label>
                <Button type="submit" disabled={busy}>
                  Find
                </Button>
              </div>
            </form>
          </Tool>
          <Tool label="More file tools" icon="ellipsis" {...toggle("more")}>
            <Button
              variant="plain"
              className="menu__item"
              disabled={busy}
              onClick={() => change({ hasHeader: !hasHeader })}
            >
              {hasHeader ? "Show header as data" : "Use first record as header"}
            </Button>
          </Tool>
        </div>
      </div>
      {filters.length > 0 && (
        <ul className="csv-file__filters" aria-label="Filters">
          {filters.map(({ column, query }) => (
            <li key={column}>
              <bdi className="csv-file__filter-value">
                {letter(column)} contains {query}
              </bdi>
              <Button
                variant="quiet"
                disabled={busy}
                aria-label={"Remove filter for column " + letter(column)}
                onClick={() => {
                  filterButton.current?.focus()
                  change({
                    filters: filters.filter((item) => item.column !== column),
                  })
                }}
              >
                Remove
              </Button>
            </li>
          ))}
        </ul>
      )}
    </>
  )
}
