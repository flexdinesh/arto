import './landing.css'
import { repo } from '../links'
import { Footer } from '../pages/_slots'
import { Copy } from './Copy'
import { formats } from './formats'

const install =
  'curl -fsSL https://raw.githubusercontent.com/flexdinesh/arto/main/scripts/install.sh | sh'

export function Landing() {
  return (
    <div className="landing">
      <nav className="landing-nav" aria-label="Main">
        <a className="landing-logo" href="/">
          <Mark />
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

        <div className="landing-band">
          <div className="landing-cells landing-places">
            <section>
              <h2>On your machine</h2>
              <p>A desktop app and a private library, with no account, token or open port.</p>
              <a href="/docs/quick-start">Quick start</a>
            </section>
            <section>
              <h2>On your server</h2>
              <p>
                Read on your phone and share with your team or by link. It is a separate library.
              </p>
              <a href="/docs/self-host">Self-host</a>
            </section>
          </div>
        </div>

        <section className="landing-band landing-formats">
          <h2>Every format opens in a reader made for it.</h2>
          <ul className="landing-cells">
            {formats.map((format) => (
              <li key={format.id}>
                <svg viewBox="0 0 24 24" aria-hidden="true" data-format={format.id}>
                  {format.mark}
                </svg>
                <div>
                  <b>{format.name}</b>
                  <p>{format.reader}</p>
                </div>
              </li>
            ))}
            <li>
              <a href="/docs/formats">When to use each format</a>
            </li>
          </ul>
        </section>

        <div className="landing-band">
          <div className="landing-cells landing-more">
            <p>
              <a href="/docs/agents">Any agent</a>
              It can use arto if it can run a command or speak MCP.
            </p>
            <p>
              <a href="/docs/artifacts">Every version</a>
              One agent can continue what another started.
            </p>
            <p>
              <a href="/docs/library">Find it later</a>
              Search, collections and ordered series.
            </p>
            <p>
              <a href={repo}>Open source</a>
              Under MIT. Arto sends nothing home.
            </p>
          </div>
        </div>
      </main>
      <footer className="landing-band landing-footer">
        <span className="landing-logo">
          <Mark />
          arto
        </span>
        <Footer />
      </footer>
    </div>
  )
}

function Mark() {
  return (
    <svg viewBox="0 0 32 32" aria-hidden="true">
      <rect x="21" y="5" width="9" height="22" />
      <circle cx="13" cy="16" r="11" />
    </svg>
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
