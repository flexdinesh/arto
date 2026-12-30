({ page, markdown, shared, readerChunk }) => {
  addEventListener("pageshow", () => pilotShown("ready"))
  const row = path => [...document.querySelectorAll("main a[href]")].find(a => a.pathname === path && a.checkVisibility())
  const main = () => document.querySelector("main")?.innerText || ""
  const frame = () => new Promise(resolve => requestAnimationFrame(resolve))
  const check = (ok, message) => {
    if (!ok) throw new Error(message + " at " + location.href + " scroll=" + scrollY + "/" + sessionStorage.top +
      " focus=" + document.activeElement?.tagName + " " + document.activeElement?.getAttribute("href") +
      " nav=" + performance.getEntriesByType("navigation")[0]?.type + " " + main().slice(0, 140))
  }
  const wait = async (what, ready) => {
    const end = performance.now() + 5000
    while (!ready()) {
      check(performance.now() < end, what)
      await frame()
    }
    await document.fonts.ready
    await frame()
    await frame()
  }
  const now = () => performance.timeOrigin + performance.now()
  const resources = () => performance.getEntriesByType("resource")
  const loaded = path => resources().some(e => new URL(e.name).pathname === path)
  const sameDocument = () => check(!readerChunk || performance.timeOrigin === Number(sessionStorage.originTime), "unexpected document navigation")
  const measure = () => {
    const scripts = resources().filter(e => new URL(e.name).pathname.endsWith(".js"))
    return {
      ms: Math.round(now() - Number(sessionStorage.start || performance.timeOrigin)),
      scripts: scripts.length,
      encodedJS: scripts.reduce((sum, e) => sum + e.encodedBodySize, 0),
      jsBytes: scripts.reduce((sum, e) => sum + e.decodedBodySize, 0),
      documentBytes: performance.getEntriesByType("navigation")[0].decodedBodySize,
    }
  }
  return {
    async library() {
      await wait("both selected types", () => row(page) && row(markdown))
      check(!main().includes("Omitted"), "draft or slide passed filters")
      check(Boolean(document.querySelector("#root")) === Boolean(readerChunk), "unexpected shell")
      if (readerChunk) {
        check(loaded("/_/api/v1/session") && loaded("/_/api/v1/library"), "library API missing")
      }
      check(document.documentElement.scrollWidth <= innerWidth, "library overflows the viewport")
      sessionStorage.originTime = performance.timeOrigin
      return measure()
    },
    async prepare() {
      // Activation claims the initial tab. Let it finish before testing Back
      // so a controller change cannot evict that document from the BFCache.
      await wait("service worker control", () => navigator.serviceWorker.controller)
      const link = row(page)
      link.scrollIntoView({block: "center", behavior: "instant"})
      link.focus({preventScroll: true})
      await frame()
      check(scrollY > 0 && document.activeElement === link, "could not reach offscreen row")
      if (readerChunk) {
        check(!loaded(readerChunk), "library eagerly loaded the Page reader")
        check(!resources().some(e => e.name.includes("/_/api/v1/artifacts/")), "library fetched reader bodies")
      }
      sessionStorage.top = scrollY
      sessionStorage.start = now()
    },
    async reader() {
      await wait("Page reader", () => location.pathname === page && main().includes("Private marker"))
      sameDocument()
      if (readerChunk) {
        check(loaded(readerChunk), "Page reader chunk missing")
        const next = document.querySelector('main nav[aria-label="Field notes"] a')
        check(next?.pathname === markdown && next.checkVisibility(), "missing next series part")
        check(new URLSearchParams(next.search).get("from") === new URLSearchParams(location.search).get("from"), "lost series return filters")
        check(loaded("/_/api/v1/artifacts/" + page.slice(3)), "Page data missing")
        check(!resources().some(e => /\/(?:csv|json|log|image|file)-(?:reader|worker)[.-]/.test(e.name)), "unrelated file reader loaded")
      }
      check(document.documentElement.scrollWidth <= innerWidth, "reader overflows the viewport")
      const timing = measure()
      sessionStorage.start = now()
      return timing
    },
    async back() {
      await wait("filtered library", () => location.pathname === "/" && row(page) && row(markdown))
      sameDocument()
      await wait("restore scroll and focused row", () => Math.abs(scrollY - Number(sessionStorage.top)) <= 1 && document.activeElement === row(page))
      check(!main().includes("Omitted"), "lost filtered results")
      const query = new URLSearchParams(location.search)
      check(query.getAll("type").sort().join() === "markdown,page" && query.get("sort") === "title" && query.get("status") === "published", "lost filters")
      return {...measure(), scroll: scrollY, before: Number(sessionStorage.top), focused: document.activeElement === row(page)}
    },
    async filters() {
      const visible = selector => [...document.querySelectorAll(selector)].find(el => el.checkVisibility())
      const opener = visible(`main button[aria-label^="Type"], main button[aria-label^="Filters"]`)
      check(opener, "no type filter trigger")
      opener.click()
      const toggle = () => visible(`label:has(input[name="type"][value="markdown"])`)
      await wait("type choices", toggle)
      toggle().click()
      await wait("remove Markdown only", () => row(page) && !row(markdown) &&
        new URLSearchParams(location.search).getAll("type").join() === "page")
      if (!toggle()) opener.click()
      await wait("reopen type choices", toggle)
      toggle().click()
      await wait("include both types", () => row(markdown) && row(page) &&
        new URLSearchParams(location.search).getAll("type").sort().join() === "markdown,page")
      check(!main().includes("Omitted"), "filter change dropped status or type")
      sameDocument()
    },
    async search() {
      await wait("keyboard search focus", () => document.activeElement.matches(`input[role="combobox"]`))
      sessionStorage.start = now()
    },
    async results() {
      await wait("live search result", () => [...document.querySelectorAll('[role="option"]')].some(e => e.checkVisibility() && e.innerText.includes("Zebra")))
      if (readerChunk) check(resources().some(e => {
        const url = new URL(e.name)
        return url.pathname === "/_/api/v1/search" && url.searchParams.get("q") === "Zebra"
      }), "live search request missing")
      return {ms: measure().ms}
    },
    async selected() {
      await wait("ArrowDown selects the matching Page", () => {
        const id = document.activeElement.getAttribute("aria-activedescendant")
        const option = id && document.getElementById(id)
        return option?.ariaSelected === "true" && option.pathname === page
      })
      sessionStorage.start = now()
    },
    async focus(enabled) {
      await wait(enabled ? "enter focus" : "leave focus", () =>
        document.body.hasAttribute("data-focus") === enabled &&
        (new URLSearchParams(location.search).get("focus") === "1") === enabled &&
        Boolean(document.querySelector("nav[aria-label='Focus']")) === enabled &&
        Boolean(document.querySelector("nav[aria-label='Artifact controls']")) !== enabled)
      sameDocument()
      check(location.pathname === page && main().includes("Private marker"), "lost the reader in focus mode")
    },
    async anonymous() {
      await wait("anonymous shared Page", () => location.pathname === shared && main().includes("Public marker"))
      check(!document.querySelector("#root") && !document.body.innerText.includes("Zebra"), "anonymous visit exposed signed-in shell")
      check(!document.querySelector(`form[action^="/p/"]`), "anonymous visit exposed owner actions")
      check(!resources().some(e => /\/(?:_\/api\/v1|static\/spa)\//.test(e.name)), "anonymous visit loaded signed-in assets")
    },
  }
}
