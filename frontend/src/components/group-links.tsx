import { useSyncExternalStore, type MouseEvent } from "react"
import { Popover as PopoverPrimitive } from "@base-ui/react/popover"
import { Link } from "@tanstack/react-router"
import type { Entry } from "@/api/client"
import { Icon } from "./icons"
import { Popover, PopoverTrigger } from "./ui/popover"
import { Sheet, SheetContent, SheetTrigger } from "./ui/sheet"

type Group = Entry["groups"][number]

const small = "(max-width: 47.99rem)"
function onSmallChange(changed: () => void) {
  const query = matchMedia(small)
  query.addEventListener("change", changed)
  return () => query.removeEventListener("change", changed)
}
const icon = (group: Group) => (group.part ? "series" : "folder")

const fact = (group: Group) =>
  group.part
    ? "Part " + group.part + " of " + group.total
    : group.total + (group.total === 1 ? " artifact" : " artifacts")

// The groups an artifact is in, behind an icon: a name on the row is too easy
// to hit instead of the artifact. The list opens as a sheet on a small screen,
// and elsewhere as a card on hover, which a press opens too and keeps.
export function GroupLinks({
  artifact,
  groups,
  from,
  onOpen,
}: {
  artifact: string
  groups: Group[]
  from: string
  onOpen?: (event: MouseEvent<HTMLAnchorElement>) => void
}) {
  const phone = useSyncExternalStore(onSmallChange, () => matchMedia(small).matches)
  // The API lists a series first, and an artifact is in at most one.
  const first = groups[0]
  if (!first) return null
  const several = groups.length > 1
  const title = several
    ? "In " + groups.length + (first.part ? " collections and series" : " collections")
    : first.part
      ? "In a series"
      : "In a collection"
  const toggle = {
    className: "lib-groups__toggle",
    "aria-label": several ? title : title + ": " + first.title,
    children: (
      <>
        <Icon name={icon(first)} />
        {several && groups.length}
      </>
    ),
  }
  return (
    <div className="lib-groups">
      {phone ? (
        <Sheet>
          <SheetTrigger {...toggle} />
          <SheetContent title={title} about={artifact}>
            <div className="sheet__list">
              {groups.map((group) => (
                <Link
                  className="sheet__option"
                  to={group.path}
                  search={{ from }}
                  onClick={onOpen}
                  key={group.path}
                >
                  <span className="sheet__mark">
                    <Icon name={icon(group)} />
                  </span>
                  <span>
                    <span className="sheet__name">{group.title}</span>{" "}
                    <span className="sheet__fact">{fact(group)}</span>
                  </span>
                  <Icon name="arrow-right" small />
                </Link>
              ))}
            </div>
          </SheetContent>
        </Sheet>
      ) : (
        <Popover>
          <PopoverTrigger openOnHover closeDelay={150} {...toggle} />
          {/* On the body, so that neither a tile nor the window's edge cuts it. */}
          <PopoverPrimitive.Portal>
            <PopoverPrimitive.Positioner className="lib-groups__menu" align="start" sideOffset={4}>
              <PopoverPrimitive.Popup className="pick__panel">
                <PopoverPrimitive.Title className="lib-groups__title">
                  {title}
                </PopoverPrimitive.Title>
                {groups.map((group) => (
                  <Link
                    className="pick__option"
                    to={group.path}
                    search={{ from }}
                    onClick={onOpen}
                    key={group.path}
                  >
                    <Icon name={icon(group)} small />
                    <span className="pick__label">{group.title}</span>
                    <span className="pick__count">{fact(group)}</span>
                  </Link>
                ))}
              </PopoverPrimitive.Popup>
            </PopoverPrimitive.Positioner>
          </PopoverPrimitive.Portal>
        </Popover>
      )}
    </div>
  )
}
