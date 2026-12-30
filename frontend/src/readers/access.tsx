import { createContext, useContext, useCallback, useState, type ReactNode } from "react"
import { Button } from "@/components/ui/button"

function reloadArtifact() {
  const url = new URL(location.href)
  for (const key of ["file_version", "offset", "line", "back", "end", "tail"])
    url.searchParams.delete(key)
  location.assign(url)
}

const Access = createContext<(status: number) => void>(() => {})
export function useFileRevoke() {
  return useContext(Access)
}

// Unmount the entire protected subtree (including dialogs and cached matches)
// when either a range request or the original page loses access.
export function FileAccess({ children }: { children: ReactNode }) {
  const outer = useFileRevoke()
  const [status, setStatus] = useState(0)
  const revoke = useCallback(
    (code: number) => {
      if ([401, 403, 404, 409].includes(code)) {
        setStatus(code)
        outer(code)
      }
    },
    [outer],
  )
  if (status)
    return (
      <p
        className="text-file__notice"
        role="alert"
        tabIndex={-1}
        ref={(node) => {
          node?.focus()
        }}
      >
        {status === 409 ? (
          <>
            This file changed.{" "}
            <Button variant="quiet" onClick={reloadArtifact}>
              Reload artifact
            </Button>
          </>
        ) : (
          <>
            This file is unavailable. <a href="/">Back to Arto</a>
          </>
        )}
      </p>
    )
  return <Access value={revoke}>{children}</Access>
}
