import { useEffect, useId, useRef, useState } from "react"
import { z } from "zod"
import { useSession } from "@/api/client"
import type { components } from "@/api/generated"
import { Load } from "@/components/common"
import { SectionSkeleton } from "@/components/skeletons"
import { Button } from "@/components/ui/button"
import { copyText } from "../../../internal/ui/static/js/clipboard.js"
import { Notice, Setting, SettingsData } from "./shared"

const setup = z.object({
  instructions: z.string(),
  files: z.string(),
  commands: z.array(z.object({ client: z.string(), command: z.string() })),
})
const agents = setup.extend({ cli: z.string(), skillCommand: z.string() }) satisfies z.ZodType<
  components["schemas"]["LocalAgents"]
>
const date = z.iso.datetime({ offset: true })
const app = z.object({
  id: z.string().min(1),
  clientName: z.string(),
  teamName: z.string(),
  status: z.enum(["Active", "Expired", "Revoked", "No team access"]),
  revocable: z.boolean(),
  createdAt: date,
  lastUsedAt: date.optional(),
  expiresAt: date,
})
const connections = setup.extend({
  notice: z.string(),
  endpoint: z.string(),
  connections: z.array(app),
}) satisfies z.ZodType<components["schemas"]["AppConnections"]>

export function CodePanel({ label, code }: { label: string; code: string }) {
  const [feedback, setFeedback] = useState("Copy")
  useEffect(() => {
    if (feedback === "Copy") return
    const timer = setTimeout(() => setFeedback("Copy"), 1800)
    return () => clearTimeout(timer)
  }, [feedback])
  async function copy(button: HTMLElement) {
    try {
      await copyText(code, button)
      setFeedback("Copied")
    } catch {
      setFeedback("Copy failed")
    }
  }
  return (
    <div className="code-block" data-lang={label}>
      <pre>
        <code>{code}</code>
      </pre>
      <Button
        type="button"
        variant="plain"
        className={"code-copy" + (feedback === "Copied" ? " is-copied" : "")}
        aria-live="polite"
        aria-label={feedback + " " + label}
        onClick={(e) => void copy(e.currentTarget)}
      >
        {feedback}
      </Button>
    </div>
  )
}

function Instructions({ data, cli }: { data: z.infer<typeof setup>; cli?: string }) {
  return (
    <Setting
      id="instructions"
      title="Add agent instructions"
      description={
        <p>
          Add this to {data.files} so every session knows about Arto.
          {cli && (
            <>
              {" "}
              <code>{cli} setup agents</code> prints it too.
            </>
          )}
        </p>
      }
    >
      <CodePanel label="markdown" code={data.instructions} />
    </Setting>
  )
}

function Commands({ commands }: Pick<z.infer<typeof setup>, "commands">) {
  return commands.map((c) => <CodePanel key={c.client} label={c.client} code={c.command} />)
}

export function AgentsPage() {
  return (
    <Load query={useSession()} fallback={<SectionSkeleton />}>
      {(session) => (
        <SettingsData session={session} title="Agents" path="/agents" schema={agents}>
          {(data) => (
            <>
              <p className="settings-intro">
                Your coding agents use the <code>{data.cli}</code> command to save pages, Markdown
                documents, Mermaid diagrams, slide decks and HTML artifacts here. It works offline,
                with no account or token.
              </p>
              {data.skillCommand && (
                <Setting
                  id="skill"
                  title="Install the skill"
                  description={
                    <p>
                      Run this in a terminal to add the arto skill to Claude Code, Codex and other
                      agents.
                    </p>
                  }
                >
                  <CodePanel label="shell" code={data.skillCommand} />
                </Setting>
              )}
              <Instructions data={data} cli={data.cli} />
              <Setting
                id="mcp"
                title="Connect over MCP (optional)"
                description={
                  <p>
                    The command is enough for most agents. To register a stdio MCP server instead,
                    run the command for your client.
                  </p>
                }
              >
                <div className="settings-stack">
                  <Commands commands={data.commands} />
                </div>
              </Setting>
            </>
          )}
        </SettingsData>
      )}
    </Load>
  )
}

export function ConnectionsPage() {
  return (
    <Load query={useSession()} fallback={<SectionSkeleton />}>
      {(session) => (
        <SettingsData
          session={session}
          title="Connected apps"
          path="/connections"
          schema={connections}
        >
          {(data) => (
            <>
              <Notice text={data.notice} />
              <Setting
                id="connect"
                title="Connect an app"
                description={
                  <>
                    <p>Add this MCP URL to your coding agent or run the command for your client.</p>
                    {session.teamsEnabled ? (
                      <p>
                        Your agent opens this site for approval. You pick one team. The app reads
                        that team’s shared artifacts and creates and edits your own there, as you.
                        To use another team, connect the app again.
                      </p>
                    ) : (
                      <p>
                        Your agent opens this site for approval. Approving lets it read and write
                        your artifacts and images as you.
                      </p>
                    )}
                  </>
                }
              >
                <div className="settings-stack">
                  <CodePanel label="MCP URL" code={data.endpoint} />
                  <Commands commands={data.commands} />
                </div>
              </Setting>
              <Instructions data={data} />
              <Setting
                id="connections"
                title="Your apps"
                list
                description={
                  <p>
                    Connections expire after 30 days without a token refresh, or after 90 days.
                    Revoking a connection stops its access immediately.
                  </p>
                }
              >
                {data.connections.length ? (
                  <ul className="item-list">
                    {data.connections.map((c) => (
                      <ConnectedApp key={c.id} connection={c} />
                    ))}
                  </ul>
                ) : (
                  <p>No connected apps yet.</p>
                )}
              </Setting>
            </>
          )}
        </SettingsData>
      )}
    </Load>
  )
}

function DateFact({ label, value }: { label: string; value?: string }) {
  const d = value ? new Date(value) : null
  return (
    <div>
      <dt className="ui-label">{label}</dt>
      <dd>
        {d ? (
          <time dateTime={value} title={d.toUTCString()}>
            {d.toLocaleDateString("en-GB", { dateStyle: "medium", timeZone: "UTC" })}
          </time>
        ) : (
          "never"
        )}
      </dd>
    </div>
  )
}

export function ConnectedApp({ connection: c }: { connection: z.infer<typeof app> }) {
  const dialog = useRef<HTMLDialogElement>(null)
  const id = useId()
  return (
    <li className="item-list__item">
      <p className="item-list__head">
        <span className="item-list__name">{c.clientName}</span>
        <span className={c.status === "Active" ? "status status--ok" : "status status--idle"}>
          {c.status}
        </span>
      </p>
      <dl className="item-list__meta">
        {c.teamName && (
          <div>
            <dt className="ui-label">Team</dt>
            <dd>{c.teamName}</dd>
          </div>
        )}
        <div>
          <dt className="ui-label">Permission</dt>
          <dd>Read and write</dd>
        </div>
        <DateFact label="Connected" value={c.createdAt} />
        <DateFact label="Last used" value={c.lastUsedAt} />
        <DateFact label="Expires" value={c.expiresAt} />
      </dl>
      {c.revocable && (
        <div className="item-list__action">
          <Button
            className="btn--danger-quiet btn--sm"
            aria-label={"Revoke " + c.clientName}
            onClick={() => dialog.current?.showModal()}
          >
            Revoke
          </Button>
          <dialog
            className="confirm"
            ref={dialog}
            aria-labelledby={id}
            aria-describedby={id + "-message"}
          >
            <form
              method="post"
              action={"/settings/connections/" + encodeURIComponent(c.id) + "/revoke"}
            >
              <div className="confirm__body">
                <h2 id={id} className="confirm__title">
                  Revoke this app?
                </h2>
                <p className="confirm__message" id={id + "-message"}>
                  <bdi>{c.clientName}</bdi> loses access at once. To use it again, connect it again
                  and approve access.
                </p>
              </div>
              <div className="confirm__actions">
                <Button type="button" onClick={() => dialog.current?.close()}>
                  Cancel
                </Button>
                <Button type="submit" className="btn--danger">
                  Revoke access
                </Button>
              </div>
            </form>
          </dialog>
        </div>
      )}
    </li>
  )
}
