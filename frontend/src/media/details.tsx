import { useId, useRef, useState } from "react"
import { Link } from "@tanstack/react-router"
import { Format, Icon } from "@/components/icons"
import { Button } from "@/components/ui/button"
import { copyText } from "../../../internal/ui/static/js/clipboard.js"
import { bytes } from "@/lib/utils"
import type { MediaView } from "./schema"

export function Details({ data, base }: { data: MediaView; base: string }) {
  const { image, uses, useTotal } = data
  const added = new Date(image.createdAt)
  const [label, setLabel] = useState("Copy path")
  const confirm = useRef<HTMLDialogElement>(null)
  const titleId = useId()
  const warningId = useId()
  async function copy(button: HTMLElement) {
    try {
      await copyText(image.path, button)
      setLabel("Copied")
    } catch {
      setLabel("Select and copy manually")
    }
  }
  return (
    <div className="viewer__details">
      <h1 className="viewer__title">
        <bdi>{image.title}</bdi>
      </h1>
      <dl className="viewer__facts">
        <dt>Type</dt>
        <dd>{image.ext.toUpperCase()}</dd>
        <dt>Dimensions</dt>
        <dd>
          {image.width} × {image.height}
        </dd>
        <dt>Size</dt>
        <dd>{bytes(data.size)}</dd>
        <dt>Added</dt>
        <dd>
          <time dateTime={image.createdAt} title={added.toUTCString()}>
            {added.toLocaleDateString(undefined, { dateStyle: "medium" })}
          </time>
        </dd>
      </dl>
      {image.alt && (
        <section className="viewer__sec">
          <h2 className="viewer__label">Description</h2>
          <p>{image.alt}</p>
        </section>
      )}
      <section className="viewer__sec">
        <h2 className="viewer__label">Used in</h2>
        {uses.length ? (
          <ul className="viewer__uses" role="list">
            {uses.map((use) => (
              <li key={use.path}>
                <Format format={use.format} />
                <Link to="/p/$id" params={{ id: use.path.slice(3) }}>
                  {use.title}
                </Link>
              </li>
            ))}
          </ul>
        ) : (
          <p className="viewer__note">No artifacts you can open use this image.</p>
        )}
        {useTotal > uses.length && (
          <p className="viewer__note">and {(useTotal - uses.length).toLocaleString()} more</p>
        )}
      </section>
      <section className="viewer__sec">
        <h2 className="viewer__label">Path</h2>
        <p className="viewer__path">{image.path}</p>
      </section>
      <div className="viewer__foot">
        <Button aria-live="polite" onClick={(event) => void copy(event.currentTarget)}>
          <Icon name="copy" small />
          {label}
        </Button>
        <Button className="btn--danger-quiet" onClick={() => confirm.current?.showModal()}>
          <Icon name="trash-2" small />
          Delete
        </Button>
        <dialog
          className="confirm"
          ref={confirm}
          aria-labelledby={titleId}
          aria-describedby={warningId}
          onCancel={(event) => event.stopPropagation()}
          onKeyDown={(event) => {
            if (event.key === "Escape") event.stopPropagation()
          }}
        >
          <form method="post" action={base + "/" + image.id + "/delete"}>
            <div className="confirm__body">
              <h2 className="confirm__title" id={titleId}>
                Delete this image?
              </h2>
              <p className="confirm__message" id={warningId}>
                “<bdi>{image.title}</bdi>” will be deleted.{" "}
                {useTotal > 0 && (
                  <>
                    It is used in {useTotal.toLocaleString()}{" "}
                    {useTotal === 1 ? "artifact" : "artifacts"} you can open.{" "}
                  </>
                )}
                Every artifact that embeds it will show a broken image.
              </p>
            </div>
            <div className="confirm__actions">
              <Button type="button" onClick={() => confirm.current?.close()}>
                Cancel
              </Button>
              <Button type="submit" className="btn--danger">
                Delete image
              </Button>
            </div>
          </form>
        </dialog>
      </div>
    </div>
  )
}
