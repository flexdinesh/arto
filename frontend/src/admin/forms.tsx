import { useId, useRef, useState, useLayoutEffect } from "react"
import { FieldError, refused } from "@/components/form-feedback"
import { Button } from "@/components/ui/button"

export function Field({
  name,
  label,
  value,
  hint,
  error,
  optional = false,
}: {
  name: "email" | "name" | "slug"
  label: string
  value?: string
  hint: string
  error?: string
  optional?: boolean
}) {
  const id = useId()
  return (
    <div className="field">
      <label className="field__label" htmlFor={id}>
        {label}
        {optional && <span className="muted"> Optional</span>}
      </label>
      <input
        id={id}
        className={name === "slug" ? "input mono" : "input"}
        name={name}
        type={name === "email" ? "email" : "text"}
        required={!optional}
        defaultValue={value}
        autoComplete="off"
        placeholder={name === "email" ? "name@example.com" : undefined}
        maxLength={name === "name" ? 80 : name === "slug" ? 40 : undefined}
        {...refused(id, error, id + "-hint")}
      />
      <p className="field__hint" id={id + "-hint"}>
        {hint}
      </p>
      <FieldError id={id} text={error} />
    </div>
  )
}

type ConfirmProps = {
  action: string
  label: string
  name: string
  title: string
  message: string
  confirm: string
  danger?: boolean
}

export function Confirm({
  action,
  label,
  name,
  title,
  message,
  confirm,
  danger = true,
}: ConfirmProps) {
  const [open, setOpen] = useState(false)
  const dialog = useRef<HTMLDialogElement>(null)
  const id = useId()
  useLayoutEffect(() => {
    if (open) dialog.current?.showModal()
  }, [open])
  return (
    <form
      method="post"
      action={action}
      onSubmit={(event) => {
        if (!open) event.preventDefault()
      }}
    >
      <Button
        type="button"
        className={danger ? "btn--sm btn--danger-quiet" : "btn--sm"}
        aria-label={name}
        onClick={() => setOpen(true)}
      >
        {label}
      </Button>
      {open && (
        <dialog
          ref={dialog}
          className="confirm"
          aria-labelledby={id}
          aria-describedby={id + "-message"}
          onClose={() => setOpen(false)}
        >
          <div className="confirm__body">
            <h2 id={id} className="confirm__title">
              {title}
            </h2>
            <p id={id + "-message"} className="confirm__message">
              {message}
            </p>
          </div>
          <div className="confirm__actions">
            <Button type="button" onClick={() => dialog.current?.close()}>
              Cancel
            </Button>
            <Button type="submit" className="btn--danger">
              {confirm}
            </Button>
          </div>
        </dialog>
      )}
    </form>
  )
}
