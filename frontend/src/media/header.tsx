import { useMedia, MOBILE_QUERY } from "@/lib/responsive"
import { Navigation } from "@/components/shell"
import { SearchButton } from "@/components/search"

export function MediaHeader({
  total,
  standalone = false,
}: {
  total?: number
  standalone?: boolean
}) {
  const mobile = useMedia(MOBILE_QUERY)
  if (mobile)
    return standalone ? null : (
      <header className="lib-mobile">
        <div className="lib-mobile__title">
          <h1>Media</h1>
          {total !== undefined && (
            <span className="lib-mobile__count">{total.toLocaleString()}</span>
          )}
        </div>
      </header>
    )
  return (
    <header className="page-head media__heading">
      <Navigation />
      <div className="page-head__text">
        {total === undefined ? (
          <p className="page-head__title">Media</p>
        ) : (
          <>
            <h1 className="page-head__title">Media</h1>
            <span className="page-head__count">
              {total.toLocaleString()} {total === 1 ? "image" : "images"}
            </span>
            <p className="comment-line">Newest first</p>
          </>
        )}
      </div>
      <div className="page-head__actions">
        <SearchButton />
      </div>
    </header>
  )
}
