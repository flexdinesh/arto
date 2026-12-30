import { useId, useRef, useState, useLayoutEffect } from "react"
import { Button } from "@/components/ui/button"

type Action = {
  action: string
  label: string
  suffix?: string
  title: string
  message: string
  confirm?: string
  role?: "admin" | "member"
}

export function Confirm(props: Action) {
  const [open, setOpen] = useState(false)
  const { label, role, suffix } = props
  return (
    <>
      <Button
        type="button"
        aria-haspopup="dialog"
        className={role ? "btn--sm" : suffix ? "btn--sm btn--danger-quiet" : "btn--danger-quiet"}
        onClick={() => setOpen(true)}
      >
        {label}
        {suffix && <span className="visually-hidden"> {suffix}</span>}
      </Button>
      {open && <Confirmation {...props} onClose={() => setOpen(false)} />}
    </>
  )
}

function Confirmation({
  action,
  label,
  title,
  message,
  confirm,
  role,
  onClose,
}: Action & { onClose: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null)
  const id = useId()
  useLayoutEffect(() => {
    dialog.current?.showModal()
  }, [])
  return (
    <dialog
      ref={dialog}
      className="confirm"
      onClose={onClose}
      aria-labelledby={id}
      aria-describedby={id + "-message"}
    >
      <form action={action} method="post">
        {role && <input type="hidden" name="role" value={role} />}
        <div className="confirm__body">
          <h2 className="confirm__title" id={id}>
            {title}
          </h2>
          <p className="confirm__message" id={id + "-message"}>
            {message}
          </p>
        </div>
        <div className="confirm__actions">
          <Button type="button" onClick={() => dialog.current?.close()}>
            Cancel
          </Button>
          <Button type="submit" className="btn--danger">
            {confirm ?? label}
          </Button>
        </div>
      </form>
    </dialog>
  )
}
