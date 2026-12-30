<p align="center">
  <img src="site/public/favicon.svg" width="72" height="72" alt="">
</p>

<h1 align="center">arto</h1>

<p align="center"><b>One artifact library for all your agents.</b></p>

<p align="center">
  <a href="https://getarto.app">Website</a> ·
  <a href="https://getarto.app/docs">Docs</a> ·
  <a href="https://getarto.app/docs/quick-start">Quick start</a> ·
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

Open **Arto** to read it. [More ways to install](https://getarto.app/docs/quick-start)

## Usage

- **[Connect any agent](https://getarto.app/docs/agents).** Claude Code, Codex,
  Grok Build and anything else that runs a command or speaks MCP.
- **[Work across agents](https://getarto.app/docs/artifacts).** One agent writes,
  another picks it up later. Every change is kept as a revision.
- **[Read every format](https://getarto.app/docs/formats).** Pages, Markdown,
  slides, diagrams, HTML, CSV, JSON, logs, text and images.
- **[Review a design](https://getarto.app/docs/formats#review-a-design).** See every screen and
  option of a planned UI at each width.
- **[Find it later](https://getarto.app/docs/library).** Search, filter and group
  what your agents wrote.
- **[Self-host](https://getarto.app/docs/self-host).** Run it on your server to
  read on your phone and share by link or with a team.

## Contribute

See [CONTRIBUTING.md](CONTRIBUTING.md). Report security problems
[privately](SECURITY.md).

## License

[MIT](LICENSE)
