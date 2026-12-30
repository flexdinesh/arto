import type { ComponentType, SVGProps } from "react"
import { cn } from "@/lib/utils"

const icons = import.meta.glob<ComponentType<SVGProps<SVGSVGElement>>>(
  "../../../internal/ui/icons/arto/*.svg",
  { eager: true, import: "default", query: "?react" },
)
export function Icon({ name, small, className }: { name: string; small?: boolean; className?: string }) {
  const Svg = icons["../../../internal/ui/icons/arto/" + name + ".svg"]
  return Svg ? <Svg aria-hidden="true" className={cn("icon", small && "icon--sm", className)} /> : null
}

const labels: Record<string, string> = {
  page: "Page",
  markdown: "Markdown",
  txt: "TXT",
  log: "Log",
  json: "JSON",
  csv: "CSV",
  html: "HTML",
  design: "Design preview",
  slides: "Slides",
  mermaid: "Mermaid",
  image: "Image",
}
export function formatLabel(format: string) {
  return labels[format] ?? format
}
export function Format({ format, file }: { format: string; file?: boolean }) {
  return (
    <span className={cn("format", "format--" + format, file && "format--file")} aria-hidden="true">
      <svg
        className="format__mark"
        viewBox="0 0 24 24"
        stroke="currentColor"
        fill="none"
        strokeWidth="1.8"
        strokeLinecap="round"
        strokeLinejoin="round"
      >
        {marks[format] ?? marks.page}
      </svg>
    </span>
  )
}

// Same duotone pictograms as ui-format.
const marks: Record<string, React.ReactNode> = {
  markdown: (
    <>
      <rect x="1.5" y="4.5" width="21" height="15" rx="3.2" fill="currentColor" fillOpacity=".13" />
      <path d="M5 15.2V9l3.2 4.1L11.5 9v6.2M17 9v6.2m-2.1-2.4 2.1 2.6 2.1-2.6" strokeWidth="1.75" />
    </>
  ),
  txt: (
    <>
      <path d="M2.5 8V5.5H15V8M8.75 5.5v13m-3 0h6" strokeWidth="2.1" />
      <path d="M14 11h7m-3.5 0v7.5" strokeWidth="2.1" opacity=".7" />
    </>
  ),
  log: (
    <>
      <path d="M4 4v16" strokeWidth="2.2" opacity=".4" />
      <path d="M9 5h11M9 9.5h8M9 14h11m-11 4.5h7" />
    </>
  ),
  json: (
    <>
      <path
        d="M9 3q-4 0-4 4v2a3 3 0 0 1-3 3 3 3 0 0 1 3 3v2q0 4 4 4M15 3q4 0 4 4v2a3 3 0 0 0 3 3 3 3 0 0 0-3 3v2q0 4-4 4"
        strokeWidth="2.2"
      />
      <path d="M12 10h.1M12 15h.1" strokeWidth="2.5" opacity=".6" />
    </>
  ),
  csv: (
    <>
      <rect fill="currentColor" fillOpacity=".17" x="2.5" y="3.5" width="19" height="17" rx="3" />
      <path d="M3 9h18M3 14.7h18M8.8 9v11m6.4-11v11" />
    </>
  ),
  html: (
    <>
      <rect x="1.8" y="3.3" width="20.4" height="17.4" rx="3.3" fill="currentColor" fillOpacity=".12" />
      <path
        d="M2 8h20M5.6 5.7h.2m2.4 0h.2M10 11.6l-3.1 2.7L10 17m4-5.4 3.1 2.7L14 17"
        strokeWidth="1.7"
      />
    </>
  ),
  design: (
    <>
      <path d="M12.2 18.5H4.6a2.4 2.4 0 0 1-2.4-2.4V6a2.4 2.4 0 0 1 2.4-2.4h13.2A2.4 2.4 0 0 1 20.2 6v1.2" />
      <rect x="14.2" y="9.6" width="7.8" height="11.8" rx="2" fill="currentColor" fillOpacity=".2" />
      <path d="M2.4 8h9.4M17.6 18.4h1" />
    </>
  ),
  slides: (
    <>
      <rect fill="currentColor" fillOpacity=".17" x="2.5" y="4.2" width="19" height="12.5" rx="2" />
      <path d="M12 17v4M8 21h8m-9-8v-2m4 2V8m4 5v-3.4" />
    </>
  ),
  mermaid: (
    <>
      <rect fill="currentColor" fillOpacity=".2" x="8.2" y="2.6" width="7.6" height="5.2" rx="1.4" />
      <rect fill="currentColor" fillOpacity=".2" x="1.8" y="15.6" width="6.4" height="5.6" rx="1.6" />
      <rect fill="currentColor" fillOpacity=".2" x="15.8" y="15.6" width="6.4" height="5.6" rx="1.6" />
      <path d="M12 8v4m-7 3.3v-1.6a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2v1.6" />
    </>
  ),
  image: (
    <>
      <rect fill="currentColor" fillOpacity=".17" x="2.5" y="3.5" width="19" height="17" rx="3" />
      <path d="m3 16.5 4.6-5a1.8 1.8 0 0 1 2.6 0l5.2 5.7 2.4-2.4c1.3-1.2 2.3.3 3.5 1.5" />
      <circle cx="15.5" cy="8.6" r="1.6" />
    </>
  ),
  page: (
    <>
      <path fill="currentColor" opacity=".25" stroke="none" d="M2 4Q7 3 12 6v14q-5-3-10-2Z" />
      <path d="M12 6.2C9.6 4.4 6.3 3.6 2.5 4.4v14c3.8-.8 7.1 0 9.5 1.8 2.4-1.8 5.7-2.6 9.5-1.8v-14c-3.8-.8-7.1 0-9.5 1.8ZM12 6.2v14" />
      <path d="M5.8 9l2.8.5M5.8 12.6l2.8.5m6.8-3.6 2.8-.5m-2.8 4.1 2.8-.5" strokeWidth="1.35" />
    </>
  ),
}
