import { memo, type CSSProperties } from "react"
import { Icon } from "@/components/icons"
import {
  brackets,
  contains,
  countLabel,
  foldable,
  hasEarlier,
  maxPins,
  plural,
  remaining,
  visible,
  type Node,
} from "../../../../internal/ui/static/js/json-tree.js"
import type { Row } from "./schema"

/** The tab stop: a value, or one of the lines that load more of it. */
export type Current = { start: number; part: "row" | "more" | "earlier" }

type LineStyle = CSSProperties & {
  "--json-level": number
  "--json-pin"?: number
}
type Props = {
  node: Node
  parent?: Row
  level: number
  pins: number
  // Only the branch that holds them receives these, so a move re-renders
  // two paths and leaves the rest of the file alone.
  current?: Current
  match?: number
}

function comma(row: Row, parent?: Row) {
  return parent?.count !== undefined && row.index < parent.count - 1 ? "," : ""
}

export const Branch = memo(function Branch({ node, parent, level, pins, current, match }: Props) {
  const { row, open, page } = node
  if (!open || !page || !foldable(row))
    return <Line node={node} parent={parent} level={level} current={current} match={match} />
  const pinned = Boolean(row.key) && pins < maxPins
  return (
    <div className={pinned ? "json-branch json-branch--pinned" : "json-branch"}>
      <Line
        node={node}
        parent={parent}
        level={level}
        pin={pinned ? pins : undefined}
        current={current}
        match={match}
        open
      />
      {hasEarlier(page) && (
        <Pager row={row} part="earlier" level={level + 1} current={current}>
          Show from the start
        </Pager>
      )}
      {page.children.map((child) => (
        <Branch
          key={child.row.start}
          node={child}
          parent={row}
          level={level + 1}
          pins={pins + Number(pinned)}
          current={current && contains(child.row, current.start) ? current : undefined}
          match={match !== undefined && contains(child.row, match) ? match : undefined}
        />
      ))}
      {page.next && (
        <Pager row={row} part="more" level={level + 1} current={current}>
          {page.partial
            ? "Show the " + (row.kind === "object" ? "keys" : "items") + " after this"
            : "Show more, " +
              plural(remaining(node), row.kind === "object" ? "key" : "item") +
              " left"}
        </Pager>
      )}
      <div className="json-line" style={lineStyle(level)} aria-hidden="true">
        <span className="json-line__text">
          <span className="json-mark">{brackets(row).close + comma(row, parent)}</span>
        </span>
      </div>
    </div>
  )
})

function lineStyle(level: number, pin?: number): LineStyle {
  return { "--json-level": level, "--json-pin": pin }
}

function Pager({
  row,
  part,
  level,
  current,
  children,
}: {
  row: Row
  part: "more" | "earlier"
  level: number
  current?: Current
  children: string
}) {
  const selected = current?.start === row.start && current.part === part
  return (
    <div
      role="treeitem"
      className="json-line json-line--more"
      style={lineStyle(level)}
      tabIndex={selected ? 0 : -1}
      aria-level={level + 1}
      aria-selected={selected}
      data-json-start={row.start}
      data-json-part={part}
    >
      {children}
    </div>
  )
}

function Line({
  node: { row },
  parent,
  level,
  pin,
  current,
  match,
  open,
}: Omit<Props, "pins"> & { pin?: number; open?: boolean }) {
  const selected = current?.start === row.start && current.part === "row"
  const fold = foldable(row)
  const mark = brackets(row)
  const end = comma(row, parent)
  return (
    <div
      role="treeitem"
      className={fold ? "json-line json-line--fold" : "json-line"}
      style={lineStyle(level, pin)}
      tabIndex={selected ? 0 : -1}
      aria-level={level + 1}
      aria-setsize={parent?.count ?? 1}
      aria-posinset={row.index + 1}
      aria-expanded={fold ? Boolean(open) : undefined}
      aria-selected={selected}
      aria-current={match === row.start || undefined}
      data-json-start={row.start}
      data-json-part="row"
    >
      {fold && <Icon name="chevron-down" small className="json-line__fold" />}
      <span className="json-line__text">
        {row.key && (
          <>
            <bdi className="json-key">{visible(row.key) + (row.keyContinues ? "…" : "")}</bdi>
            <span className="json-mark">: </span>
          </>
        )}
        {row.count === undefined ? (
          <>
            <bdi className={"json-" + row.kind}>
              {visible(row.preview ?? "") + (row.continues ? "…" : "")}
            </bdi>
            {end && <span className="json-mark">{end}</span>}
          </>
        ) : (
          <span className="json-mark">
            {open ? mark.open : mark.open + (fold ? "…" : "") + mark.close + end}
          </span>
        )}
      </span>
      {fold && !open && <span className="json-line__count">{countLabel(row)}</span>}
      {(row.continues || row.keyContinues) && (
        <button type="button" tabIndex={-1} className="json-line__continues">
          Open in Original
        </button>
      )}
    </div>
  )
}
