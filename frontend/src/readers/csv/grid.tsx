import { memo, useId, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react"
import { Button } from "@/components/ui/button"
import type { Run } from "./index"
import { letter } from "./toolbar"
import { columnWindow, rowWindow, type Page } from "./schema"
import {
  writeSelection,
  type Bounds,
  type Criteria,
  type Inspection,
  type Point,
  type Position,
  type SheetWorker,
} from "./worker"

type Props = {
  client: SheetWorker
  criteria: Criteria
  page: Page
  setPage: (next: Page) => void
  busy: boolean
  run: Run
}
type Selection = { anchor: Point; current: Point }
type Value = Inspection & { text: string; next: number | null; focus: boolean }
const arrows = new Map([
  ["ArrowUp", { row: -1, column: 0 }],
  ["ArrowDown", { row: 1, column: 0 }],
  ["ArrowLeft", { row: 0, column: -1 }],
  ["ArrowRight", { row: 0, column: 1 }],
])

function rectangle(selection?: Selection): Bounds | undefined {
  if (!selection || selection.current.row < 0) return
  const { anchor, current } = selection
  return {
    rowStart: Math.min(anchor.row, current.row),
    rowEnd: Math.max(anchor.row, current.row),
    columnStart: Math.min(anchor.column, current.column),
    columnEnd: Math.max(anchor.column, current.column),
  }
}

export const Grid = memo(function Grid({ client, criteria, page, setPage, busy, run }: Props) {
  const id = useId()
  const [selection, setSelection] = useState<Selection>()
  const [extend, setExtend] = useState(false)
  const [value, setValue] = useState<Value>()
  const [confirm, setConfirm] = useState<Bounds>()
  const inspector = useRef<HTMLElement>(null)
  const viewport = useRef<HTMLDivElement>(null)
  const pager = useRef<HTMLElement>(null)
  const focusPage = useRef<string | null>(null)
  const focusCell = useRef(false)
  const tabStop = useRef<HTMLButtonElement>(null)
  const { rowStart, columnStart, matched, headers, columns, rows } = page
  const partial =
    rows.length < Math.min(rowWindow, matched - rowStart) ||
    headers?.some((cell) => cell?.pending) ||
    rows.some((row) => row.cells.some((cell) => cell?.pending))
  const columnEnd = Math.min(columns, columnStart + columnWindow)
  const visible = Array.from({ length: columnEnd - columnStart }, (_, i) => columnStart + i)
  const bounds = rectangle(selection)
  const count = bounds
    ? (bounds.rowEnd - bounds.rowStart + 1) * (bounds.columnEnd - bounds.columnStart + 1)
    : 0
  const loaded = ({ row, column }: Point) =>
    column >= columnStart &&
    column < columnEnd &&
    (row === -1 ? !!headers : row >= rowStart && row < rowStart + rows.length)
  const current =
    selection && loaded(selection.current)
      ? selection.current
      : { row: rows.length ? rowStart : -1, column: columnStart }

  useLayoutEffect(() => {
    if (focusPage.current) {
      viewport.current?.scrollTo(0, 0)
      const buttons = Array.from(pager.current?.querySelectorAll("button") ?? [])
      const button = buttons.find((node) => node.textContent === focusPage.current)
      const next = button ?? buttons[0] ?? viewport.current
      next?.focus()
      focusPage.current = null
    }
    if (focusCell.current) {
      tabStop.current?.focus({ preventScroll: true })
      tabStop.current?.scrollIntoView({ block: "nearest", inline: "nearest" })
      focusCell.current = false
    }
  }, [page, selection])
  useLayoutEffect(() => {
    if (value?.focus) inspector.current?.focus()
  }, [value])

  function select(point: Point, range: boolean, focus = false) {
    focusCell.current = focus
    setSelection((previous) => ({
      anchor:
        range && point.row >= 0 && previous && previous.anchor.row >= 0 ? previous.anchor : point,
      current: point,
    }))
    if (point.row < 0) setExtend(false)
  }

  function move(position: Position, after: () => void) {
    run(async (signal) => {
      const next = await client.view(signal, criteria, position)
      if (signal.aborted) return
      setPage(next)
      after()
    })
  }

  function inspect(point: Inspection, focus: boolean) {
    run(async (signal) => {
      const result = await client.inspect(signal, criteria, page, point)
      if (signal.aborted) return
      const text =
        result === null ? "Missing cell" : result.text || (result.more ? "" : "Empty cell")
      setValue({ ...point, text, next: result?.nextOffset ?? null, focus })
    })
  }

  function copy(range: Bounds, confirmed = false) {
    run(async (signal) => {
      // Repeat the worker request on confirmation to recheck access and
      // version without keeping the pending clipboard string in React.
      const prepared = client.copy(signal, criteria, page, range)
      const writing = writeSelection(
        prepared.then((result) => {
          signal.throwIfAborted()
          if (result.risk && !confirmed) throw new Error("confirmation")
          return result.text
        }),
      )
      const result = await prepared
      if (signal.aborted) return
      if (result.risk && !confirmed) {
        setConfirm(range)
        return
      }
      return writing
    })
  }

  function keyDown(event: KeyboardEvent, point: Point) {
    if (busy) return
    if (
      (event.ctrlKey || event.metaKey) &&
      event.key.toLowerCase() === "c" &&
      !getSelection()?.toString() &&
      bounds
    ) {
      event.preventDefault()
      copy(bounds)
      return
    }
    const step = arrows.get(event.key)
    if (!step) return
    event.preventDefault()
    const row = Math.max(headers ? -1 : 0, Math.min(matched - 1, point.row + step.row))
    const column = Math.max(0, Math.min(columns - 1, point.column + step.column))
    const range = (event.shiftKey || extend) && point.row >= 0
    const choose = () => select({ row, column }, range, true)
    if (loaded({ row, column })) choose()
    else
      move(
        {
          rowStart: row < 0 ? rowStart : Math.floor(row / rowWindow) * rowWindow,
          columnStart: Math.floor(column / columnWindow) * columnWindow,
        },
        choose,
      )
  }

  function cell(row: number, column: number, record: number) {
    const point = { row, column }
    const active = row === current.row && column === current.column
    return {
      ref: active ? tabStop : undefined,
      tabIndex: active ? 0 : -1,
      onKeyDown: (event: KeyboardEvent) => keyDown(event, point),
      onFocus: () => {
        // Pointer focus precedes click. Keep the anchor until Shift is known.
        if (!busy && (!selection || !active || !loaded(selection.current))) select(point, true)
      },
      onClick: (event: React.MouseEvent) => {
        if (busy || event.ctrlKey || event.metaKey) return
        const range = extend || event.shiftKey
        select(point, range)
        if (!range) inspect({ record, column, offset: 0 }, event.detail === 0)
      },
    }
  }

  function step(label: string, rowStart: number, columnStart: number) {
    return (
      <Button
        variant="quiet"
        aria-disabled={busy}
        onClick={() => {
          if (!busy)
            move({ rowStart, columnStart }, () => {
              focusPage.current = label
            })
        }}
      >
        {label}
      </Button>
    )
  }

  return (
    <>
      <p id={id + "-keys"} className="visually-hidden">
        Use arrow keys to move, Shift and an arrow key to extend selection, and Enter to inspect a
        cell.
      </p>
      <div
        ref={viewport}
        className="csv-file__viewport"
        role="region"
        aria-label="Sheet scroll area"
        tabIndex={-1}
      >
        <table
          className="csv-file__grid"
          role="grid"
          aria-label="CSV sheet"
          aria-describedby={id + "-keys"}
          aria-multiselectable="true"
          aria-busy={busy}
          aria-rowcount={matched + 1}
          aria-colcount={columns + 1}
        >
          <thead>
            <tr aria-rowindex={1}>
              <th scope="col" className="csv-file__record" aria-colindex={1}>
                Record
              </th>
              {visible.map((column, i) => {
                const label = headers?.[i]
                const title = (
                  <>
                    <span className="csv-file__letter">{letter(column)}</span>
                    {label?.text && <bdi className="csv-file__label">{label.text}</bdi>}
                    {label?.pending && <span className="csv-file__mark">Pending</span>}
                    {label?.more && <span className="csv-file__mark">Continues</span>}
                  </>
                )
                return (
                  <th
                    key={column}
                    scope="col"
                    aria-colindex={column + 2}
                    aria-sort={
                      criteria.sort?.column === column
                        ? criteria.sort.direction === "asc"
                          ? "ascending"
                          : "descending"
                        : undefined
                    }
                  >
                    {headers ? (
                      <button type="button" className="csv-file__heading" {...cell(-1, column, 1)}>
                        {title}
                      </button>
                    ) : (
                      <span className="csv-file__heading">{title}</span>
                    )}
                  </th>
                )
              })}
            </tr>
          </thead>
          <tbody>
            {rows.map(({ record, cells }, i) => {
              const row = rowStart + i
              return (
                <tr key={record} aria-rowindex={row + 2}>
                  <th scope="row" className="csv-file__record" aria-colindex={1}>
                    {record}
                  </th>
                  {visible.map((column, j) => {
                    const item = cells[j]
                    const selected =
                      !!bounds &&
                      row >= bounds.rowStart &&
                      row <= bounds.rowEnd &&
                      column >= bounds.columnStart &&
                      column <= bounds.columnEnd
                    return (
                      <td key={column} aria-colindex={column + 2} aria-selected={selected}>
                        <button
                          type="button"
                          className="csv-file__cell"
                          {...cell(row, column, record)}
                        >
                          {!item ? (
                            <span className="csv-file__mark">Missing</span>
                          ) : item.pending ? (
                            <span className="csv-file__mark">Pending</span>
                          ) : !item.text && !item.more ? (
                            <span className="csv-file__mark">Empty</span>
                          ) : (
                            <>
                              <bdi className="csv-file__value">{item.text}</bdi>
                              {item.more && <span className="csv-file__mark">Continues</span>}
                            </>
                          )}
                        </button>
                      </td>
                    )
                  })}
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
      {!matched && (
        <p className="text-file__notice">
          {page.total ? "No rows match this find and filters." : "This sheet has no data rows."}
        </p>
      )}
      <nav ref={pager} className="text-file__pager csv-file__pager" aria-label="Sheet pages">
        <div className="text-file__form" role="group" aria-label="Row pages">
          {rowStart > 0 && step("Previous rows", Math.max(0, rowStart - rowWindow), columnStart)}
          {partial
            ? step("Continue sheet", rowStart, columnStart)
            : rowStart + rowWindow < matched &&
              step("Next rows", rowStart + rowWindow, columnStart)}
          {rows.length > 0 && (
            <span>
              Rows {(rowStart + 1).toLocaleString()}–{(rowStart + rows.length).toLocaleString()}
            </span>
          )}
        </div>
        <div className="text-file__form" role="group" aria-label="Column pages">
          {columnStart > 0 &&
            step("Previous columns", rowStart, Math.max(0, columnStart - columnWindow))}
          {columnEnd < columns && step("Next columns", rowStart, columnEnd)}
          <span>
            Columns {letter(columnStart)}–{letter(columnEnd - 1)}
          </span>
        </div>
      </nav>
      {value && (
        <section
          ref={inspector}
          tabIndex={-1}
          className="csv-file__inspector"
          aria-labelledby={id + "-cell"}
        >
          <h2 id={id + "-cell"}>Cell inspector</h2>
          <p className="muted">
            Record {value.record.toLocaleString()} · {letter(value.column)}
          </p>
          {value.offset > 0 && <p className="muted">Continued value</p>}
          <pre className="csv-file__inspected">{value.text}</pre>
          {value.next !== null && (
            <Button
              variant="quiet"
              disabled={busy}
              onClick={() => {
                if (value.next !== null)
                  inspect(
                    {
                      record: value.record,
                      column: value.column,
                      offset: value.next,
                    },
                    true,
                  )
              }}
            >
              Continue cell
            </Button>
          )}
        </section>
      )}
      <div className="text-file__form csv-file__selection">
        <Button
          variant="quiet"
          disabled={!bounds || busy}
          aria-pressed={extend}
          onClick={() => setExtend(!extend)}
        >
          Extend selection
        </Button>
        <Button
          variant="quiet"
          disabled={!bounds}
          aria-disabled={busy || !bounds}
          onClick={() => !busy && bounds && copy(bounds)}
        >
          {count > 1 ? "Copy range" : "Copy cell"}
        </Button>
        <span className="muted" role="status">
          {count > 0 &&
            count.toLocaleString() + (count === 1 ? " cell selected" : " cells selected")}
        </span>
      </div>
      {confirm && (
        <Confirm
          onClose={(accepted) => {
            setConfirm(undefined)
            if (accepted) copy(confirm, true)
          }}
        />
      )}
    </>
  )
})

function Confirm({ onClose }: { onClose: (accepted: boolean) => void }) {
  const ref = useRef<HTMLDialogElement>(null)
  const id = useId()
  useLayoutEffect(() => {
    const dialog = ref.current
    dialog?.showModal()
    return () => dialog?.close()
  }, [])
  return (
    <dialog
      className="confirm"
      ref={ref}
      aria-labelledby={id}
      aria-describedby={id + "-warning"}
      onCancel={(event) => {
        event.preventDefault()
        onClose(false)
      }}
    >
      <div className="confirm__body">
        <h2 className="confirm__title" id={id}>
          Copy formula-like values?
        </h2>
        <p className="confirm__message" id={id + "-warning"}>
          Spreadsheet apps may evaluate formulas when you paste the selection.
        </p>
      </div>
      <div className="confirm__actions">
        <Button variant="quiet" onClick={() => onClose(false)}>
          Cancel
        </Button>
        <Button variant="quiet" onClick={() => onClose(true)}>
          Copy anyway
        </Button>
      </div>
    </dialog>
  )
}
