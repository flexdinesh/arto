import { Layout, Link, MdxPageContextProvider } from 'vocs'

export default function NotFound() {
  return (
    <MdxPageContextProvider frontmatter={{ showAskAi: false, outline: false }}>
      <Layout>
        <h1>This page doesn't exist</h1>
        <p>
          The link may be old, or the page moved. Go to the <Link to="/docs">docs</Link>.
        </p>
      </Layout>
    </MdxPageContextProvider>
  )
}
