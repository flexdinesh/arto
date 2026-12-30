import { createFileRoute } from "@tanstack/react-router"
import { loadSession } from "@/api/navigation"
import { ProfilePage } from "@/settings/profile"

export const Route = createFileRoute("/_section/settings/")({
  loader: ({ context, preload }) => loadSession(context, undefined, preload),
  staticData: { nav: "settings", skeleton: "section" },
  component: ProfilePage,
})
