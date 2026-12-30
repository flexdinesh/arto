import { repo } from '../links'

// Vocs shows this below every docs page.
export function Footer() {
  return (
    <nav aria-label="Footer" className="site-footer">
      <a href="/docs">Docs</a>
      <a href="/docs/self-host">Self-host</a>
      <a href="/docs/security">Security</a>
      <a href={repo}>GitHub</a>
    </nav>
  )
}
