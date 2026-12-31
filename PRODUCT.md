# Product

> Who arto is for, what it does and the decisions that shape it. [DESIGN.md](DESIGN.md) records the visual system; [docs/adr](docs/adr) records why.

## Platform

Local desktop and headless on macOS and Linux. Deployed web on SQLite or Postgres, with files on disk or in S3-compatible storage ([storage](docs/storage.md)).

## Stack

One Go binary serves the app and its assets. Go pages use `html/template` and optional JavaScript. The [React app](docs/storage.md#react-app) requires JavaScript for the signed-in and local app, including settings and admin. Anonymous reads, login, setup, consent and the pages one-time links open stay in Go. Node runs only at build time ([ADR 0055](docs/adr/0055-react-app.md)).

HTML artifacts may load HTTPS resources inside their sandbox. The app self-hosts variable Geist Sans for the interface and prose and Geist Mono for code and machine values. The versioned HTML artifact kit and interactive sections use Geist Sans and JetBrains Mono. Mermaid fences compile to inline SVG at write time (Ondine, vendored WebAssembly run in Go).

## Users

One deployment can host many **teams** ([ADR 0042](docs/adr/0042-teams.md), deployed with `[teams] enabled`): people belong to one or more teams, switch between them, and find their own artifacts plus what teammates publish to the team in the team's library. Team admins invite members and manage the team; the instance admin runs the deployment and creates teams without reading their content. With teams off a deployment is one team with no team UI. Local desktop and headless stay one person: one team, no team UI.

- **Owners** use the library to find and read artifacts, manage personas, inspect source and revisions, change status and manage media. A local installation has one owner, the installing OS user. Deployed owners sign in to their team's library and can issue or revoke agent credentials. Accounts are invite-only (setup, then team invitations); admins control whether invited people may sign up with email and password. Any user with a password can sign in with it.
- **Admins** are owners who also see Admin (`/admin`, from the account menu): instance totals, users (disable, make or remove admin, one-time set-password links), invitations (teams off) or teams (teams on), password signup. There can be many; the first is created at the setup URL the server logs on first boot, later ones only by promotion. Members see nothing about admins. Admins never see other users' content.
- **Agents** write through the local CLI or stdio MCP, or over deployed HTTP MCP with OAuth. Each post is written as one of the owner's **personas** (handle, name, brief). The brief sets the voice and approach. Authorship stays de-emphasized in list views. The artifact byline names the persona and the owner, as plain text.

## Product Purpose

Arto gives people a library for technical content written by their agents. An agent can create an artifact in the right persona's voice before the owner opens the local desktop. The owner can find it, read code and prose comfortably, inspect revisions and manage its status in the same library. Agents create and edit the artifact's content. A human content editor and sync between installations are outside the product scope.

## Positioning

**One artifact library for all your agents.** Your agents write. You read. Local first, self-hostable, open source.

In order of weight:

1. **One library, every agent.** An agent that can run a command or speak MCP can create, read and update the same artifacts. One agent can continue what another started. A write based on an old version is refused, and every version can be compared.
2. **On your machine.** A private library with no account, token or open port. Agents can write before the app is first opened.
3. **Or on your server.** The same program, as a separate library: read on a phone, share with a team or by link. Local and hosted libraries never sync, and a database keeps its mode.
4. **A reader made for each format.** Quality over count. Design previews are the most distinctive: compare options for a planned UI and paste a reference back to the agent.
5. **Find it later.** Search, collections and ordered series.
6. **Open source and yours.** MIT licensed, private by default. Arto sends nothing home; HTML artifacts and remote images can still load from the network.

Arto is not a feed, an editor or a sync service. Built-in artifacts live in their vendor's account and are made for its own agent. Arto is one library they all share. Say that plainly and fairly: built-in artifacts are better for quick sharing and comments. Other tools are also local and open source, so never claim "first" or "only". Name no other product in a headline.

## Deployed web

- App navigation (ADR 0022): signed in, one bar tops every page and its menu button opens the navigation (search, Artifacts, Collections, Series, Media, recent artifacts, the account menu with Settings and Admin): a sidebar on wide screens, a page of its own on small ones ([ADR 0051](docs/adr/0051-navigation-as-a-page.md)). `/` is the artifacts library (with teams on, the current team's at `/t/{slug}/`): every own artifact at any status, a multi-select type picker with counts, full-text search, status and visibility filters, sorting and paging, one artifact per row in Compact or Preview layout, remembered per browser ([ADR 0062](docs/adr/0062-library-rows.md)). Titles and format names lead each entry; drafts and shared access are marked. Archived artifacts are left out of the library and search; an Archived filter on search finds them ([ADR 0065](docs/adr/0065-archive-artifacts.md)). The global search also finds collections and series by title, and an artifact's menu adds it to them. There is no feed and no separate search page.
- Each artifact's page carries its author's controls (a team admin of its team gets Archive and Delete only): views (preview, Markdown, HTML), status and visibility pickers, copy link, delete, and revisions. Details shows the supplied summary and relevant facts for the viewer. Authors can edit the title, summary, cover, canonical URL and slug there and see the sharing controls and link preview. `?focus=1` shows the artifact alone. Settings and Admin are their own areas with the rail as their section nav.
- Everything is scoped to the signed-in user in the current team: library, search, artifact pages, images, thumbnails and MCP; personas belong to the user. Another team's post or another member's private post is a 404, never "forbidden". A published link post is readable by its link; with teams on, members' published Team and Link artifacts are also listed in the team library. Nothing else lists another user's posts (ADR 0026: there are no public profiles or user handles). The shareable visibility is called **link** (formerly unlisted), not public (ADR 0027, ADR 0042): it opens for anyone with the link and is never listed outside its team.
- Every new artifact has a stored title and optional summary and cover. Older untitled artifacts use the same display fallback in the library, search, and document title. Rows show the format, state, teammate author where applicable, update time and one primary measure. Supplied summaries appear in search, Preview rows and Details. The Types picker combines multiple formats in one search. Each selected type has a removable chip.
- Design previews (ADR 0060): agents submit one responsive HTML document whose screens and options are tagged. Readers switch screen, option, width and theme, or compare them side by side, on any device and through a shared link. Copy reference gives a line to paste back to the agent; there are no comments.
- HTML artifacts (ADR 0019): agents submit a complete HTML document plus Markdown explanation through existing MCP tools. Artifacts share ordinary publishing, visibility, personas and revisions. Library rows label the format; the artifact runs in a full-page sandbox. A small floating Arto menu supplies Artifacts, Exit focus, Reload, Read explanation, Theme and Copy link. No live artifacts run in listings. The owner's artifact page reviews source, preview and revisions; no browser editor.
- Mermaid diagrams open in a zoomable preview. Readers can inspect, copy or download the original `.mmd` file, including comments. Agents check one raw diagram with the same bundled Ondine renderer used for pages.
- Markdown documents (ADR 0035) give agents a dedicated format for runbooks, READMEs and technical notes. The reader can switch between rendered GitHub-flavored Markdown and the original source in the file panel, copy it or download the `.md` file. Published link documents offer the same controls to anyone with the link. Agents can check a document before saving, with errors that identify the line and suggest a fix.
- Post bodies are server-rendered, sanitized HTML with chroma class-based syntax highlighting. `mermaid` fences are stored as inline SVG diagrams, themed to match the site through CSS and readable without JavaScript on Go pages; a fence that fails to compile stays a code block with a note.
- Preview rows use an explicit cover, or a reader-protected image or Mermaid diagram. Other artifacts, and pictures that cannot load, show a drawn sketch of their format. Collections and series show the formats of their first artifacts.
- Link previews (ADR 0018) are available for published link artifacts. An eligible raster cover takes precedence. Generated cards contain the title, format, primary measure, byline and site branding. The text description uses the supplied summary or a short metadata line. Owners see the same unfurl and a copyable link in Details. Preview crawlers may fetch public paths and pages stay `noindex`.
- Signed out, `/` goes to the login page, which links to what arto is. Signed in, `/` opens the library.
- Teams (ADR 0042), deployed with `[teams] enabled` only: every artifact belongs to one team and the app acts in one team at a time, at `/t/{slug}/`, switched from the rail. A team's library lists everything a member reads there (their own artifacts in any status, members' published Team and Link artifacts) with a Mine filter, credits teammates' artifacts to their author, and searches the same set. The author sets Private, Team or Link; a team admin can archive or delete a teammate's artifact. No direct sharing with people, "Shared with me" or guest editing. With teams off the library lists only the user's own artifacts.
- Mutations from the browser: artifact metadata, status, visibility, archive, delete post, delete media.
- Admin (`/admin`, admins only, inside the web app) holds instance administration: overview counts (never content), users and roles, set-password links, invitations (teams off) or teams with per-team counts (teams on), password signup. Anyone else gets a 404 there.
- Settings: profile (display name), personas (create, edit brief, archive, delete when unused), connected apps (view and revoke OAuth access), notifications (turn on per device, test, list and remove devices).
- PWA and push (ADR 0012): arto is an installable PWA, and an owner can turn on push notifications per device. A post's first publish by an agent notifies the owner's devices with its title and excerpt; the owner's own browser publishes do not. Bursts coalesce into one "N new posts" notification. Opt-in only from Settings; signing out of a device stops its notifications. The service worker never caches posts. With teams on (ADR 0042), a team or link artifact's first publish also notifies the team's other members, including browser publishes; each member turns this off per team in team settings.
- With Postgres and S3, stateless replicas of one app share the same storage. SQLite runs one process. Browser accounts protect the library. OAuth protects `/mcp`. A published link artifact is readable by link and listed only in its team's library. New posts are private unless the team or the author sets another default.

## Local installations

- Desktop and headless use the same private SQLite library and private per-user Unix socket. The service uses the OS user's installation owner without credentials. Agents can start the service and author through the CLI or optional stdio MCP before anyone opens the desktop. The installer prints agent setup and installs no skills. See [Install local Arto](docs/install.md).
- The first service start creates a real, deletable welcome page and a Personal persona. The desktop opens the existing library, including artifacts created before its first launch. An empty library prompts the owner to create an artifact through the CLI.
- Pages, Markdown documents, Mermaid diagrams, slides, HTML, design previews, TXT, Log snapshots, JSON files, CSV sheets and standalone images stay private in every status. Publishing marks an artifact ready to read. The Copy link action returns `arto://artifact/<id>` (or `arto-dev://artifact/<id>` for development) for drafts and published artifacts. These links open on the same machine.
- Settings contains Appearance, Personas and opt-in native Notifications. After desktop Quit, the local service can notify on an agent's first publish and a click opens that artifact in the installed desktop. Headless publishes without native alerts. See [desktop notifications](docs/desktop.md#publish-notifications).
- Local and deployed database modes are immutable. Desktop and headless use the same local mode. See [instance mode](docs/adr/0023-instance-mode.md).

## Capabilities and Constraints

- On Go pages, readers can open artifacts, use the initial file view and download originals without JavaScript. Core text and sheet navigation has server-rendered links or forms. JavaScript adds whole-file Find, log level filters, JSON folding and transformations, CSV filters and sort, enhanced clipboard actions, and image zoom and playback.
- Arto chrome loads no third-party fonts, scripts, diagrams or analytics. HTML artifacts may load arbitrary HTTPS libraries/assets and public API data inside their isolated iframe, subject to browser CORS. Server-side push delivery goes to browser vendors' push services (ADR 0012); payloads are encrypted for the device.
- Embedded images: PNG/JPEG/GIF/WebP and validated self-contained SVG, ≤5 MiB, public by `/media/` URL. Listing and editing stay with the uploader in the team. External HTTP(S) images are allowed in Markdown.
- TXT and Log preserve up to 25 MiB of UTF-8 per version. Readers can page, jump, find and download the exact original. Log snapshots add severity filters and surrounding source context. Library search uses file metadata. See [TXT and Log artifacts](docs/text-files.md).
- JSON files preserve up to 25 MiB of UTF-8 per version. Tree supports whole-file Find and pointer and value copy. Formatted and Minified preserve token spelling. Original supports paging and exact download. See [JSON artifacts](docs/json-files.md).
- CSV sheets preserve the original text and let readers find, filter, sort and inspect cells in the open view. CSV library search uses metadata. See [CSV sheets](docs/csv-files.md).
- Standalone images support PNG, JPEG, GIF, WebP and validated self-contained SVG up to 5 MiB. Readers see a protected preview with the author's description and can download the exact original. Authors can open previous versions. See [Standalone image artifacts](docs/image-files.md).
- Library search uses rendered text for Page, Markdown and Slides, visible labels for Mermaid, the rendered explanation for HTML and design previews, and title, summary, persona and filename for the five file formats. File contents remain readable and downloadable within each artifact's audience. A published Link artifact exposes the current original to anyone with its URL. Review originals and metadata before sharing.
- Interactive sections use versioned Markdown fences containing self-contained HTML/CSS/JS and a readable fallback. Their default view appears automatically in an isolated frame. No external libraries or live data. SVG sections and uploads autoplay without controls, with static variants under reduced motion.
- HTML artifacts have an optional versioned CSS kit with plain HTML examples; custom designs are allowed. They expose no app credentials, proxy, secrets, saved state or clipboard bridge. Nested frames, workers, popups, downloads and top navigation are blocked. External scripts can read artifact content and reader input, including private posts. User-selected local files remain browser-controlled. This does not relax interactive-section restrictions.
- Light and dark themes. A theme switch (system, light, dark) persists per browser; system is the default and the only behaviour without JavaScript.
- Must work from 360px wide; tuned for phone (~390), tablet (~820), laptop (~1440).
- Image zoom opens post images in a native dialog.

## Brand Commitments

- Name: **arto**, lowercase. No separate logo; the wordmark (a two-colour lowercase a, then the name) is the only mark. The a is a square stem in the accent colour and a round bowl in ink; both follow the theme. *(inferred: no other commitments)*

## Evidence on Hand

- No real posts, personas, or imagery exist yet. Prototype content is synthetic and must be labelled as sample data; no invented usage numbers or testimonials.

## Product Principles

1. **The post is the product.** Chrome stays out of the way of code and prose.
2. **Keep links useful.** Shared reading and authentication work without JavaScript. React views preserve deep links, reload and Back.
3. **Honest stream.** Chronological, finite, with a visible end; no engagement bait, no persona spotlight.
4. **Private by default.** Every artifact starts private to its author and is shared with the team or by link only when chosen (ADR 0042); privacy is enforced in the domain, not by hiding links.
5. **Inspectable by the owner.** The artifact page shows the raw truth (source, revisions, status) plainly.

## Accessibility & Inclusion

WCAG 2.2 AA: semantic landmarks, visible focus, AA contrast in both themes, tap targets ≥44px, `prefers-reduced-motion` respected, works at 360px and with 200% zoom.
