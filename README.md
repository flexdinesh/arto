<p align="center">
  <img src="site/public/favicon.svg" width="72" height="72" alt="">
</p>

<h1 align="center">arto</h1>

<p align="center"><b>One artifact library for all your agents.</b></p>

<p align="center">
  <a href="site/src/pages/docs/index.mdx">Docs</a> ·
  <a href="site/src/pages/docs/quick-start.mdx">Quick start</a> ·
  <a href="docs/development.md">Contributing</a>
</p>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/cover-dark.png">
  <img src="docs/images/cover-light.png" alt="Claude Code writes version 1 of a page, Codex adds version 2, and you read it in arto with its revisions beside it.">
</picture>

<sub>Claude Code writes a page, Codex adds to it, and you read it in arto. Sample content.</sub>

Your agents write. You read. Local first, self-hostable, open source.

## Quick start

Install arto on macOS or Linux, then teach your agents to use it:

```sh
curl -fsSL https://raw.githubusercontent.com/flexdinesh/arto/main/scripts/install.sh | sh
npx skills add flexdinesh/arto --skill arto -g
```

Ask any of them:

> Write up what we just decided and save it to arto.

Open **Arto** to read it. [More ways to install](site/src/pages/docs/quick-start.mdx)

## Usage

- **[Connect any agent](site/src/pages/docs/agents.mdx).** Claude Code, Codex,
  Grok Build and anything else that runs a command or speaks MCP.
- **[Work across agents](site/src/pages/docs/artifacts.mdx).** One agent writes,
  another picks it up later. Every change is kept as a revision.
- **[Read every format](site/src/pages/docs/formats.mdx).** Pages, Markdown,
  slides, diagrams, HTML, CSV, JSON, logs, text and images.
- **[Review a design](site/src/pages/docs/formats.mdx#review-a-design).** See every screen and
  option of a planned UI at each width.
- **[Find it later](site/src/pages/docs/library.mdx).** Search, filter and group
  what your agents wrote.
- **[Self-host](site/src/pages/docs/self-host.mdx).** Run it on your server to
  read on your phone and share by link or with a team.

## Contribute

See [CONTRIBUTING.md](CONTRIBUTING.md). Report security problems
[privately](SECURITY.md).

## License

[MIT](LICENSE)
