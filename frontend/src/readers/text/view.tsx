import { memo } from "react"
import { Button } from "@/components/ui/button"
import type { Position } from "./io"
import type { Match, Page, Row } from "./schema"

export const labels = ["Unknown", "TRACE", "DEBUG", "INFO", "WARN", "ERROR", "FATAL"]
export const allLevels = (1 << labels.length) - 1
export type Filter = { start: number; count: number; lines: number[] }
export type Hit = { line: number; offset?: number }
export type View = {
  position: Position
  match?: Match
  filter?: Filter
  context?: { hit: Hit; from: number; through: number; previous: View }
}

export function describe(page: Page, view: View, total: number) {
  const { context, match, filter } = view
  const first = page.rows[0]?.line
  const last = page.rows.at(-1)?.line
  if (filter) {
    const clipped = page.rows.some((row) => row.partial)
    return filter.count
      ? `Showing ${filter.start + 1}–${filter.start + filter.lines.length} of ${filter.count} lines at selected levels.${clipped ? " Some previews are clipped. Select a line and show its context to read more." : ""}`
      : "No lines at the selected levels."
  }
  if (!first) return "No text on this page."
  const range = first === last ? "Line " + first : `Lines ${first}–${last}`
  if (context)
    return `Context lines ${context.from}–${context.through} · Hit line ${context.hit.line} · Showing ${range.toLowerCase()}`
  if (match && total) return `Match ${match.ordinal} of ${total} · Line ${match.line}`
  return range
}

// The worker supplies byte offsets and a UTF-16 match length. Preserve the
// prefix when the whole match fits in a single 4096-byte source row.
export function matchOffset(match: Match) {
  return match.offset - match.lineOffset + match.length * 4 <= 4096
    ? match.lineOffset
    : match.offset
}

function matchIndex(row: Row, match: Match) {
  if (match.line !== row.line || match.offset < row.offset) return -1
  const bytes = new TextEncoder().encode(row.text)
  const before = match.offset - row.offset
  if (before >= bytes.length) return -1
  return new TextDecoder("utf-8", { ignoreBOM: true }).decode(bytes.subarray(0, before)).length
}

export function showsHit(page: Page, hit: Hit, match?: Match) {
  return page.rows.some((row) => {
    if (row.line !== hit.line) return false
    if (!match) return hit.offset == null || row.offset === hit.offset
    const index = matchIndex(row, match)
    return index >= 0 && index + match.length <= row.text.length
  })
}

function preview(text: string, log: boolean) {
  if (!log) return text
  return text.replace(/[\p{Cc}\p{Bidi_Control}\u2028\u2029]/gu, (rune) =>
    rune === "\t"
      ? rune
      : "⟦U+" + rune.charCodeAt(0).toString(16).toUpperCase().padStart(4, "0") + "⟧",
  )
}

function highlight(row: Row, log: boolean, match?: Match) {
  const index = match ? matchIndex(row, match) : -1
  if (!match || index < 0) return preview(row.text, log)
  const end = index + match.length
  return (
    <>
      {preview(row.text.slice(0, index), log)}
      <mark>{preview(row.text.slice(index, end), log)}</mark>
      {preview(row.text.slice(end), log)}
    </>
  )
}

type RowsProps = {
  page: Page
  log: boolean
  view: View
  selected?: Row
  select: (row: Row) => void
}
// A worker reports progress many times per snapshot. Reuse the visible page between updates.
export const Rows = memo(function Rows({ page, log, view, selected, select }: RowsProps) {
  return (
    <div className="text-file__rows" role="list">
      {page.rows.map((row) => (
        <div
          key={row.offset}
          className="text-file__row"
          role="listitem"
          data-line={row.line}
          data-log-hit={row.line === view.context?.hit.line ? "" : undefined}
          data-log-partial={log && row.partial ? "" : undefined}
          data-continued={row.continued ? "" : undefined}
        >
          {log ? (
            <>
              <Button
                variant="plain"
                className="text-file__number"
                aria-label={"Select line " + row.line}
                aria-pressed={row === selected}
                onClick={() => select(row)}
              >
                {row.line}
              </Button>
              <span className="text-file__level" data-level={row.level}>
                {labels[row.level]}
              </span>
            </>
          ) : (
            <span className="text-file__number">{row.line}</span>
          )}
          <bdi className="text-file__text" data-file-text="" data-offset={row.offset}>
            {highlight(row, log, view.match)}
          </bdi>
        </div>
      ))}
    </div>
  )
})
