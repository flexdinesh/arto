// The product's name: a dev copy says so beside its yellow mark (data-icon is
// set by the server on <html>).
export const appName = document.documentElement.dataset.icon === "dev" ? "Arto Dev" : "Arto"

// Same drawing as ui-mark. The stylesheet colours it, and tiles it in dev.
export function Mark() {
  return (
    <svg className="wordmark__mark" viewBox="0 0 32 32" aria-hidden="true">
      <rect className="wordmark__stem" x="21" y="5" width="9" height="22" />
      <circle className="wordmark__bowl" cx="13" cy="16" r="11" />
    </svg>
  )
}
