import { Drawer } from "@base-ui/react/drawer"
import type { ReactNode } from "react"
import { Icon } from "../icons"

export const Sheet = Drawer.Root
export const SheetTrigger = Drawer.Trigger
export const SheetClose = Drawer.Close
// Rises from the bottom edge of a small screen. A swipe down, Escape, the
// scrim or its close button dismisses it.
export function SheetContent({
  title,
  about,
  children,
  footer,
  full = false,
  container,
}: {
  title: string
  about?: string
  children: ReactNode
  footer?: ReactNode
  full?: boolean
  container?: HTMLElement | null
}) {
  return (
    <Drawer.Portal container={container ?? undefined}>
      <Drawer.Backdrop className="sheet__scrim" />
      <Drawer.Viewport className="sheet__viewport">
        <Drawer.Popup className={full ? "sheet sheet--full" : "sheet"}>
          <span className="sheet__handle" aria-hidden="true" />
          <div className="sheet__head">
            <div>
              <Drawer.Title className="sheet__title">{title}</Drawer.Title>
              {about && <Drawer.Description className="sheet__about">{about}</Drawer.Description>}
            </div>
            <Drawer.Close className="icon-btn" aria-label="Close">
              <Icon name="x" />
            </Drawer.Close>
          </div>
          {children}
          {footer && <div className="sheet__foot">{footer}</div>}
        </Drawer.Popup>
      </Drawer.Viewport>
    </Drawer.Portal>
  )
}
