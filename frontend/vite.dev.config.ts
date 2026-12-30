import { buffer } from "node:stream/consumers"
import { defineConfig, type ProxyOptions } from "vite"
import app from "./vite.config.ts"

// Keep the browser's Host and Origin together for authn.SameOrigin.
const go = { target: "http://127.0.0.1:8080", changeOrigin: false }
const base = "/__vite/"

function devDocument(html: string) {
  const end = html.indexOf("</head>")
  if (end < 0 || !html.includes('<div id="root">')) return html
  const head = html.slice(0, end)
  const entry = /<script type="module" src="\/static\/spa\/assets\/[^"/]+\.js"><\/script>/
  if (!entry.test(head)) return html

  // Use a same-origin stylesheet on settings and admin too. Vite's normal
  // dev style injection would require weakening those documents' CSP.
  const styles = /<link rel="stylesheet" href="\/static\/spa\/assets\/[^"/]+\.css">/g
  const scripts = `<link rel="stylesheet" href="${base}src/styles.css">
<script type="module" src="${base}@vite/client"></script>
<script type="module" src="${base}dev/main.ts"></script>`
  return head.replace(styles, "").replace(entry, scripts) + html.slice(end)
}

// Only buffer possible app documents. Go still chooses the renderer.
const documents: ProxyOptions = {
  ...go,
  headers: { "accept-encoding": "identity" },
  selfHandleResponse: true,
  configure(proxy) {
    proxy.on("proxyRes", (upstream, req, res) => {
      const { headers, statusCode = 502 } = upstream
      if (
        req.method !== "GET" ||
        statusCode !== 200 ||
        !headers["content-type"]?.startsWith("text/html") ||
        headers["content-encoding"]
      ) {
        res.writeHead(statusCode, headers)
        upstream.pipe(res)
        return
      }
      buffer(upstream)
        .then((body) => {
          const html = body.toString()
          const dev = devDocument(html)
          if (dev !== html) {
            delete headers["content-length"]
            delete headers.etag
          }
          res.writeHead(statusCode, headers).end(dev === html ? body : dev)
        })
        .catch(() => res.destroy())
    })
  },
}

export default defineConfig({
  ...app,
  base,
  appType: "custom",
  server: {
    host: "localhost",
    port: 5183,
    strictPort: true,
    cors: false,
    proxy: {
      "^/(?:t/[^/?]+/)?(?:(?:admin|settings|[pcs]/[^/?]+|groups/new)(?:/[^?]*)?|media(?:/[^/?]+/view)?)?(?:[?]|$)":
        documents,
      "/": {
        ...go,
        bypass(req, res) {
          // Vite prints its asset base as the app URL.
          if (req.url === base && req.headers.accept?.includes("text/html")) {
            res?.writeHead(302, { location: "/" }).end()
          }
          if (req.url?.startsWith(base)) return req.url
        },
      },
    },
  },
})
