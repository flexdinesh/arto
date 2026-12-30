This is your first **Page** in Arto. Ask your agent to write a plan, a guide,
or a report with code, diagrams, and charts.

## Choose a format

- **Page** is the default for rich text and embedded content.
- **Markdown** lets you preview the document, inspect its source, and download the original file.
- **Slides** turn a walkthrough into a presentation.
- **HTML** gives a dashboard or interactive tool its own layout.

Your local library is private. **Published** means an artifact is ready to read.

## Find and manage your work

Open **Artifacts** to browse or search. On an artifact, you can read the source
and browse previous revisions. Use a persona to choose the byline for new work.
This page uses the Personal persona. You can delete it when you're done.

## Check the local service

The desktop and command-line tools use the same background service. In a
terminal, check the running service and the installed binary:

```text
arto service status --json
arto version --json
```

To start or reuse the service from a terminal:

```text
arto service start --json
```

## Author from a terminal

Read the guide, choose a persona, and find artifact IDs:

```text
arto guide
arto persona list --json
arto artifact list --limit 5 --json
```

For an MCP client, use `arto mcp` as its stdio command. The CLI and MCP
use this installation's library and start the service when needed.
