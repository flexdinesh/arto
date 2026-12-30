import { useEffect, useEffectEvent, useRef } from "react"
import { mountDesign } from "../../../../internal/ui/static/js/design-viewer.js"
import type { Artifact } from "@/api/client"
import { Icon } from "@/components/icons"
import type { DesignView } from "@/urls"

const icons = [
  "check",
  "chevrons-up-down",
  "copy",
  "layout-grid",
  "monitor",
  "moon",
  "phone",
  "sun",
  "tablet",
  "x",
]

type Props = Pick<Artifact, "id" | "title" | "version"> & {
  screens: NonNullable<Artifact["screens"]>
  view: DesignView
  onView: (view: DesignView) => void
}

// The page for signed-out readers mounts the same viewer, so its controls
// live in one module outside React. The address is read once, on mount.
export function DesignReader({ id, title, version, screens, view, onView }: Props) {
  const root = useRef<HTMLDivElement>(null)
  const source = useRef<HTMLDivElement>(null)
  const change = useEffectEvent(onView)
  const mount = useEffectEvent((node: HTMLElement, from: ParentNode) =>
    mountDesign(node, { id, title, version, screens, view, icons: from, onChange: (next) => change(next) }),
  )
  useEffect(() => {
    if (root.current && source.current) return mount(root.current, source.current)
  }, [id, version])
  return (
    <>
      <h1 className="visually-hidden">{title}</h1>
      <div className="design" ref={root} />
      <div hidden ref={source}>
        {icons.map((name) => (
          <span data-icon={name} key={name}>
            <Icon name={name} />
          </span>
        ))}
      </div>
    </>
  )
}
