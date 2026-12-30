import { useLayoutEffect, useRef, type ReactNode } from "react"
import type { z } from "zod"
import { RequestError, useData, useSession, type Session } from "@/api/client"
import { Failure, Load } from "@/components/common"
import { PageFeedback } from "@/components/form-feedback"
import { SectionSkeleton } from "@/components/skeletons"
import { Section } from "@/components/section"

type Props<T> = {
  path: string
  schema: z.ZodType<T>
  title: string | ((data: T) => string)
  actions?: (data: T, session: Session) => ReactNode
  children: (data: T, session: Session) => ReactNode
}

export function AdminPage<T>(props: Props<T>) {
  const session = useSession()
  return (
    <Load query={session} fallback={<SectionSkeleton />}>
      {(s) =>
        s.admin ? (
          <Screen {...props} session={s} />
        ) : (
          <Failure error={new RequestError(404)} retry={session.refetch} />
        )
      }
    </Load>
  )
}

function Screen<T>({
  session,
  path,
  schema,
  title,
  actions,
  children,
}: Props<T> & { session: Session }) {
  const query = useData(session, "/_/api/v1/admin" + path, schema, "form")
  return (
    <Load query={query} fallback={<Section session={session} area="admin" />}>
      {(data) => (
        <Section
          session={session}
          area="admin"
          title={typeof title === "string" ? title : title(data)}
          actions={actions?.(data, session)}
        >
          <Notice />
          <PageFeedback />
          {children(data, session)}
        </Section>
      )}
    </Load>
  )
}

// Move the server's one-shot notice below the tabs. It leaves with this page.
function Notice() {
  const host = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    const flash = document.querySelector("body > .flash")
    if (flash) host.current?.append(flash)
  }, [])
  return <div className="contents" ref={host} />
}

export function DateTime({ date, day = false }: { date: string; day?: boolean }) {
  const value = new Date(date)
  const stamp = value.toLocaleDateString("en-GB", {
    day: "numeric",
    month: "short",
    year: "numeric",
    timeZone: "UTC",
  })
  const full = stamp + ", " + value.toISOString().slice(11, 16) + " UTC"
  return (
    <time dateTime={date} title={full}>
      {day ? stamp : full}
    </time>
  )
}

export const number = new Intl.NumberFormat("en").format
