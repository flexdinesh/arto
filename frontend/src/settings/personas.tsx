import { Link } from "@tanstack/react-router"
import { z } from "zod"
import { useSession } from "@/api/client"
import type { components } from "@/api/generated"
import { Load } from "@/components/common"
import { SectionSkeleton } from "@/components/skeletons"
import { Alert, FieldError, refused } from "@/components/form-feedback"
import { Button } from "@/components/ui/button"
import { useFormResponse } from "@/form-response"
import { Field, Notice, Setting, SettingsData } from "./shared"

const summary = z.object({
  name: z.string(),
  handle: z.string().regex(/^[a-z0-9_-]+$/),
  archived: z.boolean(),
  postCount: z.number().int().nonnegative(),
})
const list = z.object({ notice: z.string(), personas: z.array(summary) }) satisfies z.ZodType<
  components["schemas"]["PersonaList"]
>
const detail = z.object({
  notice: z.string(),
  persona: summary,
  brief: z.string(),
}) satisfies z.ZodType<components["schemas"]["PersonaDetails"]>

function count(n: number) {
  return n + (n === 1 ? " artifact" : " artifacts")
}

export function PersonasPage() {
  return (
    <Load query={useSession()} fallback={<SectionSkeleton />}>
      {(session) => (
        <SettingsData session={session} title="Personas" path="/personas" schema={list}>
          {({ notice, personas }) => (
            <>
              <Notice text={notice} />
              <Setting
                id="personas"
                title="Your personas"
                list
                description={
                  <p>
                    Each artifact belongs to one persona. Agents read a persona’s brief to decide
                    when and how to write as it.
                  </p>
                }
              >
                {personas.length ? (
                  <ul className="item-list">
                    {personas.map((p) => (
                      <li key={p.handle} className="item-list__item">
                        <p className="item-list__head">
                          <Link
                            className="item-list__name"
                            to="/settings/personas/$handle"
                            params={{ handle: p.handle }}
                          >
                            {p.name}
                          </Link>
                          <span className="item-list__sub">@{p.handle}</span>
                          {p.archived && <span className="status status--idle">Archived</span>}
                        </p>
                        <p className="item-list__aside ui-label num">{count(p.postCount)}</p>
                      </li>
                    ))}
                  </ul>
                ) : (
                  <p>No personas yet. Create one below.</p>
                )}
              </Setting>
              <Setting id="new-persona" title="New persona">
                <PersonaForm />
              </Setting>
            </>
          )}
        </SettingsData>
      )}
    </Load>
  )
}

export function PersonaForm({ data }: { data?: z.infer<typeof detail> }) {
  const { alert, errors, values } = useFormResponse("persona")
  return (
    <form
      className="settings-stack"
      method="post"
      action={data ? "/settings/personas/" + data.persona.handle : "/settings/personas"}
    >
      <Alert text={alert} />
      <Field id="name" label="Name" error={errors.name}>
        <input
          className="input"
          id="name"
          name="name"
          autoComplete="off"
          required
          maxLength={64}
          defaultValue={values.name ?? data?.persona.name}
          {...refused("name", errors.name)}
        />
      </Field>
      <Field
        id="handle"
        label="Handle"
        error={errors.handle}
        hint={
          <>
            2 to 32 lowercase letters, digits, <code>_</code> or <code>-</code>, starting with a
            letter or digit. Agents pass it to post as this persona.
          </>
        }
      >
        <input
          className="input mono"
          id="handle"
          name="handle"
          autoComplete="off"
          required
          maxLength={33}
          defaultValue={values.handle ?? data?.persona.handle}
          {...refused("handle", errors.handle, "handle-hint")}
          autoCapitalize="none"
          spellCheck={false}
        />
      </Field>
      <Field
        id="brief"
        label="Brief"
        error={errors.brief}
        hint="Up to 2,000 characters. Agents read this to decide when and how to write as this persona."
      >
        <textarea
          className="input textarea"
          id="brief"
          name="brief"
          rows={8}
          maxLength={2000}
          defaultValue={values.brief ?? data?.brief}
          {...refused("brief", errors.brief, "brief-hint")}
        />
      </Field>
      <Button type="submit" variant="primary">
        {data ? "Save persona" : "Create persona"}
      </Button>
    </form>
  )
}

export function PersonaPage({ handle }: { handle: string }) {
  return (
    <Load query={useSession()} fallback={<SectionSkeleton />}>
      {(session) => (
        <SettingsData
          key={handle}
          session={session}
          title={(data) => data.persona.name}
          path={"/personas/" + encodeURIComponent(handle)}
          schema={detail}
        >
          {(data) => <EditPersona data={data} />}
        </SettingsData>
      )}
    </Load>
  )
}

export function EditPersona({ data }: { data: z.infer<typeof detail> }) {
  const removal = useFormResponse("delete")
  const p = data.persona
  const base = "/settings/personas/" + p.handle
  const action = p.archived ? "Unarchive" : "Archive"
  return (
    <>
      <Notice text={data.notice} />
      <Setting
        id="persona"
        title={p.name}
        description={
          <>
            <p>
              <span className="mono">@{p.handle}</span> · {count(p.postCount)}
            </p>
            {p.archived && (
              <>
                <p>
                  <span className="status status--idle">Archived</span>
                </p>
                <p>Agents can’t write as this persona. Its artifacts stay.</p>
              </>
            )}
            <p>
              <Link to="/settings/personas">All personas</Link>
            </p>
          </>
        }
      >
        <PersonaForm data={data} />
      </Setting>
      <Setting
        id="archive"
        title={action}
        description={
          <>
            <p>
              {p.archived
                ? "Unarchive to let agents write as this persona again."
                : "Archived personas keep their artifacts, but agents can no longer write as them."}
            </p>
            {p.postCount > 0 && <p>This persona has artifacts, so it can’t be deleted.</p>}
          </>
        }
      >
        <Alert text={removal.alert} />
        <form method="post" action={base + (p.archived ? "/unarchive" : "/archive")}>
          <Button type="submit">{action} persona</Button>
        </form>
      </Setting>
      {p.postCount === 0 && (
        <Setting
          id="delete"
          title="Delete"
          description={
            <p>This persona has no artifacts, so it can be deleted. This can’t be undone.</p>
          }
        >
          <form className="settings-stack" method="post" action={base + "/delete"}>
            <div className="field">
              <label className="check check--danger">
                <input
                  type="checkbox"
                  id="confirm"
                  name="confirm"
                  value="yes"
                  required
                  {...refused("confirm", removal.errors.confirm)}
                />
                <span>Delete @{p.handle} permanently</span>
              </label>
              <FieldError id="confirm" text={removal.errors.confirm} />
            </div>
            <Button className="btn--danger-quiet" type="submit">
              Delete persona
            </Button>
          </form>
        </Setting>
      )}
    </>
  )
}
