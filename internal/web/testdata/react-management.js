(page, id, group) => {
  addEventListener("pageshow", () => pilotShown("ready"))
  const mobile = matchMedia("(max-width: 63.999rem)").matches
  const root = "/p/" + id
  const historyPath = root + "/revisions/"
  const find = selector => document.querySelector(selector)
  const visible = selector => [...document.querySelectorAll(selector)].find(el => el.checkVisibility())
  const param = key => new URLSearchParams(location.search).get(key)
  const check = (ok, message) => {
    if (!ok) throw new Error(message + " at " + location.href + " " + document.body.innerText.slice(0, 200))
  }
  const wait = async (what, ready) => {
    const end = performance.now() + 5000
    while (!ready()) {
      check(performance.now() < end, what)
      await new Promise(resolve => requestAnimationFrame(resolve))
    }
    await document.fonts.ready
    check(find("#root main") && param("from") === "sort=title", "lost React shell or library filters")
    check(param("group") === group, "lost collection context")
    check(document.documentElement.scrollWidth <= innerWidth, "page overflows the viewport")
  }
  const focus = selector => {
    const target = visible(selector)
    check(target, "missing " + selector)
    target.focus()
    check(document.activeElement === target, "could not focus " + selector)
    return target
  }
  const opener = mobile ? 'main button[aria-label="More actions"]' : 'main nav [aria-keyshortcuts="i"]'
  const panelRoot = mobile ? ".inspector" : "main aside"
  const edit = panelRoot + ' a[href^="' + root + '/metadata/edit"]'
  const panel = name => location.pathname === page && param("panel") === name &&
    document.activeElement === find(panelRoot) &&
    (mobile || visible('main aside nav a[aria-current="page"]'))
  const chooseDetails = async () => {
    if (!mobile || param("panel") === "details") return
    const choose = () => [...document.querySelectorAll(".sheet button")]
      .find(button => button.checkVisibility() && button.innerText.includes("Details and sharing"))
    await wait("details action", choose)
    choose().click()
  }
  const details = async () => {
    await chooseDetails()
    await wait("owner details", () => panel("details") && visible(edit))
  }
  const revision = version => panelRoot + ' a[href^="' + historyPath + version + '?"]'
  const sameDocument = () => check(sessionStorage.startDocument === String(performance.timeOrigin),
    "unexpected document navigation")
  return {
    async reader() {
      await wait("reader", () => visible(opener) && find("article")?.innerText.includes("Revised route"))
      sessionStorage.startDocument = performance.timeOrigin
      focus(opener)
    },
    details,
    async revisionsTab() {
      if (mobile) {
        const close = visible('.sheet button[aria-label="Close"]')
        if (close) {
          focus('.sheet button[aria-label="Close"]').click()
          await wait("panel closed", () => !visible('.sheet'))
        }
        focus('main button[aria-label="More actions"]').click()
        await wait("revisions action", () => visible('.sheet a[href*="panel=revisions"]'))
        focus('.sheet a[href*="panel=revisions"]')
        return
      }
      focus('main aside nav a[href*="panel=revisions"]')
    },
    async revisions(version) {
      await wait("revision links", () => panel("revisions") && visible(revision(1)) &&
        visible(revision(version))?.closest('[aria-current="true"]'))
    },
    async closed() {
      await wait("Escape restores the opener", () => !param("panel") &&
        !visible(panelRoot) && document.activeElement === visible(opener))
      sameDocument()
    },
    edit() {
      focus(edit)
    },
    async title() {
      const selector = 'main input[name="title"]'
      await wait("metadata editor", () => location.pathname === root + "/metadata/edit" &&
        visible(selector)?.value === "Route report")
      sameDocument()
      focus(selector)
      find(selector).select()
    },
    save() {
      focus('main form:has(input[name="title"]) button[type="submit"]')
    },
    async saved() {
      await details()
      check(find("body > .flash")?.innerText.includes("Metadata saved"), "missing save notice")
      check(find("article h1")?.textContent === "Final report", "saved title missing from reader")
      focus(panelRoot + ' button[aria-label="Status: Published"]')
    },
    async draft() {
      const option = panelRoot + ' form:has(input[name="status"][value="draft"]) button:enabled'
      await wait("draft option", () => visible(option))
      focus(option)
    },
    first() {
      sessionStorage.startDocument = performance.timeOrigin
      focus(revision(1))
    },
    async snapshot(version) {
      const body = version === 1 ? "Original route" : "Revised route"
      await wait("historical source", () => location.pathname === historyPath + version &&
        visible("main pre code")?.textContent.trim() === body && !find("body > .flash"))
      check([...document.querySelectorAll("main dd")].some(dd => dd.textContent === "Route report"),
        "snapshot showed the current title")
      sameDocument()
    },
    newer() {
      focus('main a[rel="prev"]')
    },
    compare() {
      focus('main a[href^="' + historyPath + '2/diff"]')
    },
    async bodyDiff() {
      await wait("source comparison", () => location.pathname === historyPath + "2/diff" &&
        visible("main code del")?.textContent.includes("Original route") &&
        visible("main code ins")?.textContent.includes("Revised route"))
      sameDocument()
    },
    async titleDiff() {
      await wait("metadata comparison", () => location.pathname === historyPath + "3/diff" &&
        visible("main dd del")?.textContent.includes("Route report") &&
        visible("main dd ins")?.textContent.includes("Final report"))
      sessionStorage.startDocument = performance.timeOrigin
      focus('main a[rel="next"]')
    },
    current() {
      focus('main a[aria-label="Current version"]')
    },
  }
}
