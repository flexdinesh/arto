import { useSession, useData, type Session } from "@/api/client"
import { Load } from "@/components/common"
import { FormSkeleton } from "@/components/skeletons"
import { stringifySearch } from "@/urls"
import { Details, Heading, Problem, useGroupChange } from "./forms"
import { formSchema } from "./schema"
import type { NewGroupSearch } from "./search"

export function NewGroupPage({ slug, search }: { slug?: string; search: NewGroupSearch }) {
  const query = useSession(slug)
  return (
    <Load query={query} fallback={<FormSkeleton />}>
      {(session) => {
        const path = session.home + "_/api/v1/groups/new" + stringifySearch(search)
        return <Create key={session.userId + path} session={session} path={path} />
      }}
    </Load>
  )
}
function Create({ session, path }: { session: Session; path: string }) {
  const query = useData(session, path, formSchema, "form")
  const change = useGroupChange(path)
  return (
    <Load query={query} fallback={<FormSkeleton />}>
      {(form) => (
        <main id="main" className="shell-page lib">
          <Heading
            title={"New " + form.kind}
            kind={form.kind}
            back={form.back}
            backLabel={form.backLabel}
          />
          <Problem change={change} />
          <Details group={form} change={change} local={session.local} />
        </main>
      )}
    </Load>
  )
}
