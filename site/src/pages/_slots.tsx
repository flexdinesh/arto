import geist from '@fontsource-variable/geist/files/geist-latin-wght-normal.woff2?url'
import mono from '@fontsource-variable/geist-mono/files/geist-mono-latin-wght-normal.woff2?url'
import { preload } from 'react-dom'
import { repo } from '../links'

// Vocs shows this below every docs page.
export function Footer() {
  // In the static HTML's head, so the fonts are on their way before the stylesheets ask for them.
  for (const font of [geist, mono]) {
    preload(font, { as: 'font', type: 'font/woff2', crossOrigin: 'anonymous' })
  }
  return (
    <nav aria-label="Footer" className="site-footer">
      <a href="/docs">Docs</a>
      <a href="/docs/self-host">Self-host</a>
      <a href="/docs/security">Security</a>
      <a href={repo}>GitHub</a>
    </nav>
  )
}
