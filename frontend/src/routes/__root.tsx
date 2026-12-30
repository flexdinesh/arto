import { createRootRouteWithContext, Outlet } from "@tanstack/react-router"
import type { RouterContext } from "@/api/navigation"
import { RequestError } from "@/api/client"
import { Failure } from "@/components/common"
import { Button } from "@/components/ui/button"

export const Route = createRootRouteWithContext<RouterContext>()({
  component: Outlet,
  errorComponent: ({ error }) => {
    if (error instanceof RequestError)
      return <Failure error={error} retry={() => location.reload()} />
    // A deployment may have replaced the lazy chunk. Resetting the
    // boundary would just request the same missing module.
    return (
      <main id="main" className="empty empty--error" role="alert">
        <h1 className="empty__title">Couldn’t load this page</h1>
        <p className="empty__actions">
          <Button onClick={() => location.reload()}>Reload page</Button>
          <a className="btn" href="/">
            Artifacts
          </a>
        </p>
      </main>
    )
  },
})
