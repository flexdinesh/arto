import { defineConfig } from 'vocs/config'
import { install, repo, site } from './src/links'

// The landing page is React, so its Markdown twin for agents is written here.
const landingMarkdown = `# One artifact library for all your agents.

Your agents write. You read. Local first, self-hostable, open source.

\`\`\`sh
${install}
\`\`\`

macOS and Linux. [Other ways to install](/docs/quick-start)

- [Quick start](/docs/quick-start): a desktop app and a private library on your machine.
- [Self-host](/docs/self-host): read on your phone and share with your team or by link.
- [Connect your agent](/docs/agents): it can use arto if it can run a command or speak MCP.
- [Formats](/docs/formats): every format opens in a reader made for it.`

export default defineConfig({
  title: 'arto',
  description:
    'One artifact library for all your agents. Your agents write. You read. Local first, self-hostable, open source.',
  baseUrl: site,
  renderStrategy: 'full-static',
  ogImageUrl: `${site}/og.png`,
  head: {
    // Vocs adds <base href={baseUrl}>, which loads every asset from that origin,
    // also on localhost, previews and any other domain.
    base: false,
    link: [{ rel: 'apple-touch-icon', href: '/apple-touch-icon.png' }],
    meta: {
      themeColor: [
        { content: '#ffffff', media: '(prefers-color-scheme: light)' },
        { content: '#202226', media: '(prefers-color-scheme: dark)' },
      ],
    },
  },
  // The host clones without history, so git has no real dates.
  sitemap: { include: (path) => path !== '/404', lastmod: false },
  markdown: {
    output: {
      components: [
        { module: './src/landing/Landing.tsx', export: 'Landing', render: () => landingMarkdown },
      ],
    },
  },
  accentColor: 'light-dark(#12664f, #94dcc8)',
  iconUrl: '/favicon.svg',
  logoUrl: { light: '/logo-light.svg', dark: '/logo-dark.svg' },
  sidebar: [
    {
      text: 'Start',
      items: [
        { text: 'Introduction', link: '/docs' },
        { text: 'Quick start', link: '/docs/quick-start' },
      ],
    },
    {
      text: 'Guides',
      items: [
        { text: 'Connect your agent', link: '/docs/agents' },
        { text: 'Work across agents', link: '/docs/artifacts' },
        { text: 'Formats', link: '/docs/formats' },
        { text: 'Find and organize', link: '/docs/library' },
        { text: 'Self-host', link: '/docs/self-host' },
        { text: 'Share', link: '/docs/sharing' },
      ],
    },
    {
      text: 'Reference',
      items: [
        { text: 'CLI', link: '/docs/cli' },
        { text: 'MCP tools', link: '/docs/mcp' },
        { text: 'Configuration', link: '/docs/config' },
        { text: 'Security', link: '/docs/security' },
      ],
    },
  ],
  topNav: [
    { text: 'Docs', link: '/docs' },
    { text: 'GitHub', link: repo },
  ],
  editLink: {
    link: `${repo}/edit/main/site/src/pages/:path`,
    text: 'Edit this page on GitHub',
  },
})
