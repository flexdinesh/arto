import {
  createContext,
  useContext,
  useLayoutEffect,
  useState,
  type Dispatch,
  type ReactNode,
  type SetStateAction,
} from "react"
import { useMatches } from "@tanstack/react-router"
import type { Session } from "@/api/client"

// The rail's destinations. A layout route mounts the shell once; each route
// says which destination it belongs to in its static data.
export type NavArea = "artifacts" | "collections" | "series" | "media" | "search" | "settings" | "admin"
export type NavRoute =
  | "library"
  | "collection"
  | "series"
  | "new-group"
  | "media"
  | "media-item"
  | "search"
  | "artifact"
  | "settings"
  | "admin"
export type SkeletonKind = "library" | "media" | "media-item" | "artifact" | "form" | "section"

declare module "@tanstack/react-router" {
  interface StaticDataRouteOption {
    nav?: NavRoute
    skeleton?: SkeletonKind
  }
}

// The destination itself is the current page. A page inside it (an artifact,
// a group, an image) marks the destination as current without being it.
export type NavCurrent = { area: NavArea; page: boolean }

// A page reports what only its response knows: the team it belongs to and,
// for an artifact read in a group, the group's kind.
export type Place = { home?: string; nav?: NavArea }

const SetPlace = createContext<Dispatch<SetStateAction<Place | undefined>>>(() => undefined)

export function usePlaceState() {
  return useState<Place>()
}

export function PlaceProvider({
  set,
  children,
}: {
  set: Dispatch<SetStateAction<Place | undefined>>
  children: ReactNode
}) {
  return <SetPlace.Provider value={set}>{children}</SetPlace.Provider>
}

// Report before paint so the rail never shows another team's place.
export function useShellPlace({ home, nav }: Place) {
  const set = useContext(SetPlace)
  useLayoutEffect(() => {
    set({ home, nav })
    return () => set(undefined)
  }, [set, home, nav])
}

// Group kinds seen in this document, by group id, so revisions and edit pages
// opened from a group reader keep highlighting the group's destination.
const groupKinds = new Map<string, NavArea>()
export function rememberGroup(path: string) {
  const kind = path.startsWith("/c/")
    ? "collections"
    : path.startsWith("/s/")
      ? "series"
      : undefined
  if (kind) groupKinds.set(path.slice(3), kind)
  return kind
}

export function inHome(session: Session, home?: string): Session {
  if (!home || home === session.home) return session
  const team = session.teams.find((t) => "/t/" + t.slug + "/" === home)
  return { ...session, home, teamId: team?.id ?? session.teamId }
}

export function searchText(search: unknown, key: string) {
  if (!search || typeof search !== "object" || !(key in search)) return undefined
  const value: unknown = Reflect.get(search, key)
  return typeof value === "string" ? value : undefined
}

export function navCurrent(
  route: NavRoute | undefined,
  search: unknown,
  place?: Place,
): NavCurrent | undefined {
  switch (route) {
    case "library": {
      const show = searchText(search, "show")
      return {
        area: show === "collections" ? "collections" : show === "series" ? "series" : "artifacts",
        page: true,
      }
    }
    case "collection":
      return { area: "collections", page: false }
    case "series":
      return { area: "series", page: false }
    case "new-group":
      return {
        area: searchText(search, "kind") === "series" ? "series" : "collections",
        page: false,
      }
    case "media":
      return { area: "media", page: true }
    case "media-item":
      return { area: "media", page: false }
    case "search":
      return { area: "search", page: true }
    case "artifact": {
      const group = searchText(search, "group")
      const area = place?.nav ?? (group ? groupKinds.get(group) : "artifacts")
      return area && { area, page: false }
    }
    case "settings":
      return { area: "settings", page: true }
    case "admin":
      return { area: "admin", page: true }
    default:
      return undefined
  }
}

// The deepest matched route: its static data, search and params.
export function useLeaf() {
  const leaf = useMatches({ select: (matches) => matches[matches.length - 1] })
  return {
    staticData: leaf?.staticData,
    search: leaf?.search,
    params: leaf?.params,
  }
}

export function useNavCurrent(place?: Place) {
  const { staticData, search } = useLeaf()
  return navCurrent(staticData?.nav, search, place)
}

let clicked: { id: string; title: string; format: string } | undefined

// The row a reader clicked: its title and format shape the skeleton while the
// artifact loads. Memory only, never history state or storage; the artifact's
// own response (or its 404) replaces it.
export function rememberOpening(path: string, title: string, format: string) {
  clicked = { id: path.replace(/^\/p\//, ""), title, format }
}
export function opening(id?: string) {
  return id && clicked?.id === id ? clicked : undefined
}
