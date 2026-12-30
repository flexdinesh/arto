import { defineConfig } from 'vocs/config'
import { repo } from './src/links'

export default defineConfig({
  title: 'arto',
  description:
    'One artifact library for all your agents. Your agents write. You read. Local first, self-hostable, open source.',
  // The public origin comes from the host's build settings (ADR 0061).
  baseUrl: process.env.SITE_URL,
  renderStrategy: 'full-static',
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
