import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type MouseEvent,
} from "react"
import type { z } from "zod"
import { Icon } from "@/components/icons"
import { Button } from "@/components/ui/button"
import { Popover, PopoverTrigger, PopoverContent, PopoverClose } from "@/components/ui/popover"
import { bytes } from "@/lib/utils"
import {
  addChildren,
  countLabel,
  foldable,
  foldAction,
  initialTree,
  loadedCount,
  maxLoaded,
  nodePath,
  openBytes,
  pinBelow,
  pointerLabel,
  prune,
  replace,
  reveal,
  setAll,
  type Cursor,
  type Node,
} from "../../../../internal/ui/static/js/json-tree.js"
import { FileAccess } from "../access"
import { Branch, type Current } from "./lines"
import { branches, matches, type JSONInfo, type Row } from "./schema"
import { useWorker } from "./worker"

type Props = {
  file: JSONInfo
  focus: boolean
  openSource: (offset?: number) => void
}
type Results = z.infer<typeof matches>
type Hit = Results["matches"][number]

export function JSONReader(props: Props) {
  return (
    <FileAccess key={props.file.originalUrl}>
      <Tree {...props} />
    </FileAccess>
  )
}

/** The line an event came from, by the data its element carries. */
function lineOf(target: EventTarget) {
  const item = target instanceof Element ? target.closest<HTMLElement>('[role="treeitem"]') : null
  if (!item) return
  const { jsonStart, jsonPart: part } = item.dataset
  if (part !== "row" && part !== "more" && part !== "earlier") return
  return {
    item,
    current: { start: Number(jsonStart), part } satisfies Current,
  }
}

function Tree({ file, openSource }: Props) {
  const { activity, busy, run, copy, stop } = useWorker(file)
  const [root, setRoot] = useState(() => initialTree(file.initial))
  const [current, setCurrent] = useState<Current>({
    start: root.row.start,
    part: "row",
  })
  const [query, setQuery] = useState("")
  const [search, setSearch] = useState<{ results: Results; hit: Hit }>()
  const tree = useRef<HTMLDivElement>(null)
  const head = useRef<HTMLDivElement>(null)
  const latest = useRef(root)
  const focusLine = useRef(false)
  const path = nodePath(root, current.start).map((node) => node.row)
  const selected = path.at(-1) ?? root.row
  const hit = search?.hit
  const match = hit?.path.at(-1)?.start
  const fold = foldAction(root)
  const small = file.sizeBytes <= openBytes

  useLayoutEffect(() => {
    if (!focusLine.current) return
    focusLine.current = false
    tree.current?.querySelector<HTMLElement>('[tabindex="0"]')?.focus()
  }, [current, root])
  useEffect(() => (tree.current ? pinBelow(tree.current, head.current) : undefined), [])

  function update(next: Node, start?: number, focus = true) {
    latest.current = next
    setRoot(next)
    if (start !== undefined) setCurrent({ start, part: "row" })
    focusLine.current = focus
  }
  function move(item?: Element) {
    const line = item && lineOf(item)
    if (!line) return
    focusLine.current = true
    setCurrent(line.current)
  }

  function load(node: Node, part: Current["part"], quiet = false) {
    const cursor: Cursor | undefined = part === "more" ? node.page?.next : undefined
    const append = part === "more" && !node.page?.partial
    if (loadedCount(latest.current) >= maxLoaded) update(prune(latest.current), undefined, false)
    if (loadedCount(latest.current) >= maxLoaded)
      return stop("This page is full. Collapse a section, then show more.")
    const { start, kind } = node.row
    return run(
      "Loading JSON…",
      // Small files arrive expanded, and so does each further page of them.
      {
        type: small ? "expand" : "children",
        parentStart: start,
        parentKind: kind,
        cursor,
      },
      branches,
      (result) => {
        const shown = nodePath(latest.current, start).at(-1) ?? node
        const next = replace(latest.current, addChildren(shown, result, append))
        if (quiet) update(next, undefined, false)
        else update(next, part === "row" ? start : (result.rows[0]?.start ?? start))
        return ""
      },
      { quiet },
    )
  }
  const open = useRef(() => {
    if (foldable(root.row) && small) load(root, "row", true)
  })
  useEffect(() => {
    open.current()
  }, [])

  function foldAll() {
    stop()
    if (fold !== "load") {
      const start = fold === "fold" ? root.row.start : undefined
      return update(setAll(latest.current, fold === "open"), start, false)
    }
    run(
      "Expanding…",
      {
        type: "expand",
        parentStart: root.row.start,
        parentKind: root.row.kind,
      },
      branches,
      (result) => {
        update(addChildren(latest.current, result, false), root.row.start, false)
        return ""
      },
    )
  }
  function activate(line: Current) {
    stop()
    // Two clicks can land before a render: fold what the last one left.
    const node = nodePath(latest.current, line.start).at(-1)
    if (!node) return
    setCurrent(line)
    focusLine.current = true
    if (line.part !== "row") load(node, line.part)
    else if (node.page) update(replace(latest.current, { ...node, open: !node.open }), line.start)
    else if (foldable(node.row)) load(node, "row")
  }
  function original(row: Row) {
    stop()
    openSource(row.start === match ? hit?.offset : row.keyContinues ? row.keyStart : row.start)
  }
  function click(event: MouseEvent) {
    const line = lineOf(event.target)
    // Selecting text to copy must not fold the line it ends on.
    if (!line || window.getSelection()?.isCollapsed === false) return
    const row = nodePath(root, line.current.start).at(-1)?.row
    if (row && event.target instanceof Element && event.target.closest(".json-line__continues"))
      original(row)
    else activate(line.current)
  }
  function key(event: KeyboardEvent) {
    const line = lineOf(event.target)
    if (!line || event.target !== line.item || event.metaKey || event.ctrlKey || event.altKey)
      return
    const items = [...(tree.current?.querySelectorAll('[role="treeitem"]') ?? [])]
    const index = items.indexOf(line.item)
    const nodes = nodePath(root, line.current.start)
    const node = line.current.part === "row" ? nodes.at(-1) : undefined
    const opened = node?.open && node.page
    switch (event.key) {
      case "ArrowDown":
        move(items[index + 1])
        break
      case "ArrowUp":
        move(items[index - 1])
        break
      case "Home":
        move(items[0])
        break
      case "End":
        move(items.at(-1))
        break
      case "ArrowRight":
        if (opened) move(items[index + 1])
        else if (node && foldable(node.row)) activate(line.current)
        break
      case "ArrowLeft": {
        const parent = nodes.at(node ? -2 : -1)
        if (opened) activate(line.current)
        else if (parent) {
          focusLine.current = true
          setCurrent({ start: parent.row.start, part: "row" })
        }
        break
      }
      case "Enter":
      case " ":
        activate(line.current)
        break
      default:
        return
    }
    event.preventDefault()
  }
  function find(ordinal: number) {
    function show(results: Results) {
      const found = results.matches.find((item) => item.ordinal === ordinal)
      const row = found?.path.at(-1)
      if (!found || !row) {
        setSearch(undefined)
        return "No matches in keys or values."
      }
      setSearch({ results, hit: found })
      update(reveal(latest.current, found.path), row.start)
      return "Match " + ordinal.toLocaleString() + " of " + results.count.toLocaleString() + "."
    }
    if (search?.results.matches.some((item) => item.ordinal === ordinal)) stop(show(search.results))
    else run("Searching keys and values…", { type: "find", query, ordinal }, matches, show)
  }
  const count = search?.results.count ?? 0
  const ordinal = hit?.ordinal ?? 1
  const foldLabel = fold === "fold" ? "Collapse all" : "Expand all"
  return (
    <section className="text-file text-file--bare json-file" aria-label="JSON file">
      <div className="file-head" ref={head}>
        <div className="text-file__tools">
          {path.length > 1 ? (
            <>
              <p className="file-tools__facts json-file__path">{pointerLabel(path)}</p>
              <Button
                variant="icon"
                aria-label="Copy path"
                title="Copy path"
                onClick={() => copy({ type: "pointer", path }, "Path copied.")}
              >
                <Icon name="copy" />
              </Button>
            </>
          ) : (
            <p className="file-tools__facts">
              {root.row.count !== undefined && countLabel(root.row) + " · "}
              {bytes(file.sizeBytes)}
            </p>
          )}
          <div className="file-tools">
            <Button variant="quiet" disabled={!fold} title={foldLabel} onClick={foldAll}>
              <Icon name="chevrons-up-down" small />
              <span className="file-tools__label">{foldLabel}</span>
            </Button>
            <div className="pick">
              <Popover>
                <PopoverTrigger className="btn btn--quiet" title="Find">
                  <Icon name="search" small />
                  <span className="file-tools__label">Find</span>
                </PopoverTrigger>
                <PopoverContent
                  className="file-panel file-panel--find"
                  aria-label="Find keys and values"
                >
                  <form
                    className="file-panel__group"
                    onSubmit={(event) => {
                      event.preventDefault()
                      find(1)
                    }}
                  >
                    <div className="file-panel__row">
                      <label className="text-file__query">
                        <span className="visually-hidden">Find keys and values</span>
                        <input
                          className="input"
                          type="search"
                          placeholder="Find keys and values"
                          autoComplete="off"
                          maxLength={512}
                          required
                          value={query}
                          onChange={(event) => {
                            stop()
                            setQuery(event.target.value)
                            setSearch(undefined)
                          }}
                        />
                      </label>
                      <Button type="submit">Find</Button>
                    </div>
                    <div className="file-panel__row">
                      <Button
                        variant="icon"
                        aria-label="Previous match"
                        disabled={count < 2}
                        onClick={() => find(ordinal === 1 ? count : ordinal - 1)}
                      >
                        <Icon name="arrow-up" />
                      </Button>
                      <Button
                        variant="icon"
                        aria-label="Next match"
                        disabled={count < 2}
                        onClick={() => find(ordinal === count ? 1 : ordinal + 1)}
                      >
                        <Icon name="arrow-down" />
                      </Button>
                    </div>
                  </form>
                </PopoverContent>
              </Popover>
            </div>
            <div className="pick">
              <Popover>
                <PopoverTrigger
                  className="icon-btn"
                  aria-label="More file tools"
                  title="More file tools"
                >
                  <Icon name="ellipsis" />
                </PopoverTrigger>
                <PopoverContent className="file-panel menu" aria-label="More file tools">
                  <PopoverClose
                    className="menu__item"
                    onClick={() =>
                      copy(
                        {
                          type: "value",
                          start: selected.start,
                          end: selected.end,
                        },
                        "Value copied.",
                      )
                    }
                  >
                    <Icon name="copy" small />
                    Copy value
                  </PopoverClose>
                  {(selected.keyContinues || selected.continues || match === selected.start) && (
                    <PopoverClose className="menu__item" onClick={() => original(selected)}>
                      <Icon name="code-xml" small />
                      Open in Original
                    </PopoverClose>
                  )}
                </PopoverContent>
              </Popover>
            </div>
          </div>
        </div>
        {activity}
      </div>
      <div
        role="tree"
        className="json-tree"
        aria-label="JSON"
        aria-busy={busy}
        ref={tree}
        onClick={click}
        onKeyDown={key}
      >
        <Branch node={root} level={0} pins={0} current={current} match={match} />
      </div>
    </section>
  )
}
