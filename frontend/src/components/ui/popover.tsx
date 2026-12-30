import { Popover as PopoverPrimitive } from "@base-ui/react/popover"
import { useRef, type KeyboardEvent } from "react"
import { cn } from "@/lib/utils"

export const Popover = PopoverPrimitive.Root
export const PopoverTrigger = PopoverPrimitive.Trigger
export const PopoverClose = PopoverPrimitive.Close

const CHOICE = "a[href], button:not(:disabled), input[type=checkbox]"

// Up, Down, Home and End move through a menu's choices, as js/menu.js does.
function move(event: KeyboardEvent<HTMLElement>) {
  const { target, currentTarget: menu, key } = event
  if (event.metaKey || event.ctrlKey || event.altKey || event.defaultPrevented) return
  if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(key)) return
  if (!(target instanceof HTMLElement) || target.matches("input:not([type=checkbox]), select, textarea"))
    return
  const choices = Array.from(menu.querySelectorAll<HTMLElement>(CHOICE)).filter(
    (choice) => choice.getClientRects().length > 0,
  )
  const at = choices.indexOf(target)
  const next =
    key === "Home"
      ? 0
      : key === "End"
        ? choices.length - 1
        : at < 0
          ? 0
          : (at + (key === "ArrowDown" ? 1 : -1) + choices.length) % choices.length
  event.preventDefault()
  choices[next]?.focus()
}

export function PopoverContent({
  className,
  ...props
}: Omit<PopoverPrimitive.Popup.Props, "className"> & { className?: string }) {
  // The picker sizes to its enclosing toolbar, including inside the mobile navigation.
  const container = useRef<HTMLDivElement>(null)
  // A menu opens on the choice in use, so the arrows start from there.
  const current = () =>
    container.current?.querySelector<HTMLElement>(
      "a[aria-current], button[aria-current]:not(:disabled)",
    ) ?? true
  return (
    <div className="contents" ref={container}>
      <PopoverPrimitive.Portal container={container} className="contents">
        <PopoverPrimitive.Positioner className="spa-positioner">
          <PopoverPrimitive.Popup
            data-slot="popover-content"
            className={cn("pick__panel", className)}
            initialFocus={current}
            onKeyDown={move}
            {...props}
          />
        </PopoverPrimitive.Positioner>
      </PopoverPrimitive.Portal>
    </div>
  )
}
