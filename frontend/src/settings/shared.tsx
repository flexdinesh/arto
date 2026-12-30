import { useLocation } from "@tanstack/react-router"
import type { ReactNode } from "react"
import type { z } from "zod"
import { useData, type Session } from "@/api/client"
import { Load } from "@/components/common"
import { FieldError } from "@/components/form-feedback"
import { Section } from "@/components/section"
import { stringifySearch } from "@/urls"

// Only forward the notice code. Go owns the allowed messages and all
// validation. Forms submit directly to the document handlers, and a refused
// one comes back with the document (form-response.ts).
export function SettingsData<T>({
  session,
  path,
  schema,
  title,
  children,
}: {
  session: Session
  path: string
  schema: z.ZodType<T>
  title: string | ((data: T) => string)
  children: (data: T) => ReactNode
}) {
  const notice = useLocation({
    select: (location) => new URLSearchParams(location.searchStr).get("notice"),
  })
  const query = useData(
    session,
    "/_/api/v1/settings" + path + stringifySearch({ notice }),
    schema,
    "form",
  )
  return (
    <Load query={query} fallback={<Section session={session} area="settings" />}>
      {(data) => (
        <Section
          session={session}
          area="settings"
          title={typeof title === "function" ? title(data) : title}
        >
          {children(data)}
        </Section>
      )}
    </Load>
  )
}

export function Notice({ text }: { text: string }) {
  return text ? (
    <div className="flash" role="status">
      <p className="flash__text">{text}</p>
    </div>
  ) : null
}

export function Setting({
  id,
  title,
  description,
  children,
  list = false,
}: {
  id: string
  title: string
  description?: ReactNode
  children: ReactNode
  list?: boolean
}) {
  return (
    <section
      className={list ? "settings-list" : "settings-section"}
      aria-labelledby={id + "-heading"}
    >
      <header>
        <h2 id={id + "-heading"}>{title}</h2>
        {description}
      </header>
      {children}
    </section>
  )
}

export function Field({
  id,
  label,
  children,
  hint,
  error,
}: {
  id: string
  label: string
  children: ReactNode
  hint?: ReactNode
  error?: string
}) {
  return (
    <div className="field">
      <label className="field__label" htmlFor={id}>
        {label}
      </label>
      {children}
      {hint && (
        <p className="field__hint" id={id + "-hint"}>
          {hint}
        </p>
      )}
      <FieldError id={id} text={error} />
    </div>
  )
}
