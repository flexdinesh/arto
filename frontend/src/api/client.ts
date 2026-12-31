import { z } from "zod"
import { queryOptions, useQuery } from "@tanstack/react-query"
import { csvInfo } from "../readers/csv/schema"
import { imageInfo } from "../readers/image/schema"
import { jsonInfo } from "../readers/json/schema"
import { sourceSchema } from "../readers/source/schema"
import { textInfo } from "../readers/text/schema"
import type { components } from "./generated"

type Schema = components["schemas"]
export type Session = Schema["Session"]
export type Entry = Schema["Entry"]
export type Artifact = Schema["Artifact"]
export type Library = Schema["Library"]

const text = z.string()
const count = z.number().int().nonnegative()
const home = z.literal("/admin").or(text.regex(/^\/(?:t\/[a-z0-9-]+\/)?$/))
const path = text.regex(/^\/[^/\\]/)
const group = z.object({ title: text, path })
const place = group.extend({ part: count, total: count.positive() })
const common = {
  id: text.min(1),
  title: text,
  path: text.regex(/^\/p\/[^/\\?#]+$/),
  format: text,
  updatedAt: z.iso.datetime({ offset: true }),
  status: text,
  visibility: text,
  summary: text,
}
const items = z.array(
  z.object({
    ...common,
    archived: z.boolean(),
    metric: text,
    author: text,
    cover: text,
    groups: z.array(place),
  }),
)

const designScreen = z.object({
  key: text,
  name: text,
  options: z.array(z.object({ key: text, label: text, name: text })).optional(),
})

export const responses = {
  session: z.object({
    userId: text.min(1),
    displayName: text,
    admin: z.boolean(),
    local: z.boolean(),
    teamsEnabled: z.boolean(),
    home,
    teamId: text,
    teams: z.array(z.object({ id: text, name: text, slug: text, admin: z.boolean() })),
  }) satisfies z.ZodType<Session>,
  library: z.object({
    items,
    total: count,
    offset: count,
    limit: count.positive(),
    formats: z.array(z.object({ value: text, label: text, count })),
    archivedTotal: count,
  }) satisfies z.ZodType<Library>,
  search: z.object({
    items,
    total: count,
    groups: z.array(group),
    archivedTotal: count,
  }) satisfies z.ZodType<Schema["Search"]>,
  recent: z.object({ items }) satisfies z.ZodType<Schema["Recent"]>,
  source: sourceSchema satisfies z.ZodType<Schema["Source"]>,
  artifact: z
    .object({
      ...common,
      id: text.regex(/^[a-z0-9]{1,64}$/),
      format: z.enum([
        "page",
        "markdown",
        "slides",
        "mermaid",
        "html",
        "design",
        "txt",
        "log",
        "csv",
        "json",
        "image",
      ]),
      downloadUrl: path,
      hasSource: z.boolean(),
      canCopy: z.boolean(),
      file: z.discriminatedUnion("format", [textInfo, csvInfo, jsonInfo]).optional(),
      image: imageInfo.optional(),
      screens: z.array(designScreen).optional(),
      bodyHtml: text,
      byline: text,
      canEdit: z.boolean(),
      canDelete: z.boolean(),
      home,
      version: count.positive(),
      copyUrl: text,
      archivedAt: z.iso.datetime({ offset: true }).optional(),
      order: z
        .object({
          groups: z.array(group).min(1),
          items: z.array(group).min(1),
          part: count,
        })
        .optional(),
    })
    .refine(({ id, version, format, file, image, downloadUrl }) => {
      // Bind the reader, its worker input and the attachment to one snapshot.
      const snapshot = id + "/" + version
      if (format === "image") {
        return (
          !file &&
          image?.path === "/_/images/" + snapshot &&
          downloadUrl === "/_/files/" + snapshot + "/original"
        )
      }
      if (image) return false
      if (format === "txt" || format === "log" || format === "csv" || format === "json") {
        return (
          file?.format === format &&
          file.originalUrl === downloadUrl &&
          downloadUrl === "/_/files/" + snapshot + "/original"
        )
      }
      return !file && downloadUrl === "/_/source/" + id
    }) satisfies z.ZodType<Artifact>,
}

export class RequestError extends Error {
  constructor(readonly status: number) {
    super("Request failed")
  }
}

function send(path: string, options: RequestInit) {
  return fetch(path, {
    ...options,
    credentials: "same-origin",
    mode: "same-origin",
    cache: "no-store",
    redirect: "error",
    headers: { Accept: "application/json" },
  })
}

// Each mutation owns its conflict and validation payload. Never replay a write.
export async function postForm(path: string, fields: URLSearchParams): Promise<Response> {
  const result = await send(path, { method: "POST", body: fields })
  if (result.status === 401) throw new RequestError(result.status)
  return result
}

export async function request<T>(path: string, schema: z.ZodType<T>, signal: AbortSignal) {
  const result = await send(path, { signal })
  if (!result.ok) throw new RequestError(result.status)
  return schema.parse(await result.json())
}

// Only the local owner has a fixed identity. With teams off, Recent contains
// only the verified user's own entries, so it stays fresh for a while.
const reuseMs = 30_000

// Reading pages stay in memory, never in storage, for five minutes after
// their last observer leaves. A revisit renders the last view at once and
// revalidates it in the background; the response that loaded the page
// counts as fresh while it mounts, so a cold visit reads once.
export const readMs = 5 * 60_000
export const settleMs = 2_000

// Forms never reuse a response: their inputs start from what Go returns now.
// Personal settings and instance administration are forms.
export type Cache = "read" | "form"
const account = /^\/_\/api\/v1\/(?:settings|admin)(?:[/?]|$)/

function strict(path: string, cache: Cache) {
  return cache === "form" || account.test(path)
}

export function dataQuery<T>(session: Session, path: string, schema: z.ZodType<T>, cache: Cache) {
  const reuse = !session.teamsEnabled && path === "/_/api/v1/recent"
  const form = strict(path, cache)
  return queryOptions({
    // Personal settings and instance administration do not belong to the last
    // team visited in another tab. A team change must not unmount their forms.
    queryKey: [session.userId, account.test(path) ? null : session.teamId, path],
    queryFn: ({ signal }) => request(path, schema, signal),
    gcTime: form ? 0 : readMs,
    staleTime: form ? 0 : reuse ? reuseMs : settleMs,
  })
}

// A failed check replaces the page with its error, cached or not.
function checked<Q extends { isError: boolean }>(query: Q, hide: boolean) {
  return query.isError || hide ? { ...query, data: undefined } : query
}

export function useRead<T>(options: ReturnType<typeof dataQuery<T>>, enabled = true) {
  return checked(useQuery({ ...options, enabled }), false)
}

export function useData<T>(
  session: Session,
  path: string,
  schema: z.ZodType<T>,
  cache: Cache,
  enabled = true,
) {
  const query = useQuery({ ...dataQuery(session, path, schema, cache), enabled })
  // A form's remount can beat the zero-delay GC timer. Don't show a previous
  // response while checking access again.
  return checked(
    query,
    strict(path, cache) && !query.isFetchedAfterMount && query.fetchStatus !== "idle",
  )
}

export function sessionQuery(slug?: string) {
  const path = "/_/api/v1/session" + (slug ? "?slug=" + encodeURIComponent(slug) : "")
  return queryOptions({
    queryKey: ["session", path],
    queryFn: ({ signal }) => request(path, responses.session, signal),
    gcTime: readMs,
    staleTime: ({ state }) => (state.status === "success" && state.data?.local ? reuseMs : 0),
    refetchOnReconnect: "always",
    refetchOnMount: false,
  })
}

export function useSession(slug?: string) {
  return useQuery(sessionQuery(slug))
}
