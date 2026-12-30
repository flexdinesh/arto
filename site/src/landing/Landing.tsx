import './landing.css'
import { repo } from '../links'
import { Copy } from './Copy'
import { formats } from './formats'

const install =
  'curl -fsSL https://raw.githubusercontent.com/flexdinesh/arto/main/scripts/install.sh | sh'

export function Landing() {
  return (
    <div className="landing">
      <nav className="landing-nav" aria-label="Main">
        <a className="landing-logo" href="/">
          <svg viewBox="0 0 32 32" aria-hidden="true">
            <rect x="21" y="5" width="9" height="22" />
            <circle cx="13" cy="16" r="11" />
          </svg>
          arto
        </a>
        <a href="/docs">Docs</a>
        <a href={repo}>GitHub</a>
      </nav>
      <main>
        <header className="landing-top">
          <h1>One artifact library for all your agents.</h1>
          <p className="landing-dek">
            Your agents write. You read.
            <br />
            Local first, <span className="landing-keep">self-hostable</span>, open source.
          </p>
          <div>
            <div className="landing-install">
              {/* Focusable, so the arrow keys can scroll it. */}
              <code tabIndex={0} role="group" aria-label="Install command">
                {install}
              </code>
              <Copy text={install} />
            </div>
            <p className="landing-note">
              macOS and Linux. <a href="/docs/quick-start">Other ways to install</a>
            </p>
          </div>
        </header>

        <div className="landing-relay">
          <ol>
            <li>
              <p>
                <b>Claude Code</b> writes it
              </p>
              <p className="landing-say">“Write up why a retry charges twice. Save it to arto.”</p>
              <p className="landing-version">Version 1</p>
            </li>
            <li>
              <p>
                <b>Codex</b> adds to it
              </p>
              <p className="landing-say">“Add the replay results to the retry write-up in arto.”</p>
              <p className="landing-version">Version 2</p>
            </li>
            <li>
              <p>
                <b>You</b> read it
              </p>
            </li>
          </ol>
          <Reader theme="light" />
          <Reader theme="dark" />
        </div>
        <p className="landing-sample">Sample content.</p>

        <section className="landing-formats">
          <h2>Every format opens in a reader made for it.</h2>
          <ul>
            {formats.map((format) => (
              <li key={format.id}>
                <svg viewBox="0 0 24 24" aria-hidden="true" data-format={format.id}>
                  {format.mark}
                </svg>
                {format.name}
              </li>
            ))}
          </ul>
        </section>

        <div className="landing-facts">
          <p>
            Keep your library <a href="/docs/quick-start">on your machine</a>, private, with no
            account, token or open port.
          </p>
          <p>
            Or <a href="/docs/self-host">on your server</a>, to read on your phone and share with
            your team or by link. It is a separate library.
          </p>
          <p>
            <a href="/docs/agents">Any agent</a> can use arto if it can run a command or speak MCP.
          </p>
          <p>
            <a href={repo}>Open source</a> under MIT. Arto sends nothing home.
          </p>
        </div>
      </main>
    </div>
  )
}

// CSS shows the one for the current theme. The browser never loads the other.
function Reader({ theme }: { theme: 'light' | 'dark' }) {
  return (
    <picture data-theme={theme}>
      <source
        media="(max-width: 1100px)"
        srcSet={`/landing/reader-phone-${theme}.png`}
        width={780}
        height={944}
      />
      <img
        src={`/landing/reader-desk-${theme}.png`}
        width={2120}
        height={1060}
        loading="lazy"
        alt="The write-up open in arto, with both versions kept"
      />
    </picture>
  )
}
