import "./api/validation"
import { createRoot } from "react-dom/client"
import { createRouter, RouterProvider } from "@tanstack/react-router"
import { QueryClientProvider } from "@tanstack/react-query"
import { createNavigationClient } from "./api/navigation"
import { guardSession } from "./api/visibility"
import { clearFormResponse, takeFormResponse } from "./form-response"
import { routerOptions } from "./router-options"
import { routeTree } from "./routeTree.gen"

const root = document.getElementById("root")
if (!root) throw new Error("Missing application root")
// React supplies exactly one title across route changes, replacing the Go document title.
document.querySelector("head > title")?.remove()
takeFormResponse()
const app = createRoot(root)
const deployed = document.body.hasAttribute("data-signed-in")
const client = createNavigationClient(endSession, deployed)
if (deployed) guardSession(client)
const router = createRouter({
  routeTree,
  context: { queryClient: client },
  ...routerOptions,
})
declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router
  }
}

// Go consumes a flash cookie on the redirect. Its notice lives outside the
// React root. Neither it nor the answer to a form post should follow the
// reader into a different page.
const notice = document.querySelector("body > .flash")
const unsubscribe = router.subscribe("onResolved", ({ fromLocation, pathChanged }) => {
  if (fromLocation && pathChanged) {
    notice?.remove()
    clearFormResponse()
    unsubscribe()
  }
})

let ended = false
function endSession() {
  if (ended) return
  ended = true
  document.body.hidden = true
  client.clear()
  app.unmount()
  document.title = "Arto"
  location.reload()
}
// A page left for another document keeps no visible content in the
// back/forward cache snapshot. Restored, it shows its last view again and
// rechecks every query on screen in the background: a 401 or another user
// ends the session, like a return to the tab.
window.addEventListener("pagehide", () => {
  root.hidden = true
})
window.addEventListener("pageshow", (event) => {
  if (!event.persisted || ended) return
  root.hidden = false
  void client.refetchQueries({ type: "active" })
})
app.render(
  <QueryClientProvider client={client}>
    <RouterProvider router={router} />
  </QueryClientProvider>,
)
