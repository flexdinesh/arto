({ series, first, second, image, viewer }) => {
  addEventListener("pageshow", () => pilotShown("ready"))
  const mobile = matchMedia("(max-width: 63.999rem)").matches
  const find = selector => document.querySelector(selector)
  const visible = selector => [...document.querySelectorAll(selector)].filter(el => el.checkVisibility())
  const link = (path, scope = "main") => visible(scope + " a[href]").find(a => a.pathname === path)
  const params = url => new URLSearchParams(url.search)
  const check = (ok, message) => {
    if (!ok) throw new Error(message + " at " + location.href + " " + document.body.innerText.slice(0, 180))
  }
  const wait = async (message, ready) => {
    const end = performance.now() + 5000
    while (!ready()) {
      check(performance.now() < end, message)
      await new Promise(resolve => requestAnimationFrame(resolve))
    }
    check(find("#root main"), "expected the signed-in React app")
  }
  const inSeries = url => {
    const query = params(url)
    const from = new URLSearchParams(query.get("from"))
    return query.get("group") === series.slice(3) && from.get("show") === "series" && from.get("sort") === "title"
  }
  let tile
  return {
    async openSeries() {
      await wait("series in library", () => link(series))
      link(series).click()
      await wait("original series part", () => location.pathname === series && link(first, "main ol"))
      check(!link(second, "main ol"), "unadded part already present")
    },
    chooseAdd() {
      const add = visible("main a[href]").find(a => a.pathname === series && params(a).get("mode") === "add")
      check(add, "missing add action")
      add.click()
    },
    async addPart() {
      const add = () => link(second, "main ol")?.closest("li").querySelector("button:enabled")
      await wait("add second part", add)
      add().click()
    },
    async readFirst() {
      await wait("saved series", () => location.pathname === series && !params(location).has("mode") &&
        link(first, "main ol") && link(second, "main ol"))
      const parts = visible("main ol a[href]")
      check(parts.length === 2 && parts[0].pathname === first && parts[1].pathname === second &&
        parts.every(inSeries), "wrong reading order or return filters")
      parts[0].click()
    },
    async reader() {
      const next = () => link(second, 'main nav[aria-label="Journey"]')
      await wait("series reader", () => location.pathname === first &&
        find("main")?.innerText.includes("Route marker") && next())
      check(inSeries(location) && inSeries(next()), "lost group or library filters in reader")
    },
    async openMedia() {
      if (mobile && !visible('.tabbar')[0]) {
        const back = visible('main a[aria-label^="Back to"]')[0]
        check(back, "missing reader back")
        back.click()
        await wait("back to browsing", () => visible('.tabbar')[0])
      }
      const media = () => mobile ? visible('.tabbar a[href="/media"]')[0] : link("/media", "#nav")
      check(media(), "missing media destination")
      media().click()
      await wait("media grid", () => location.pathname === "/media" && link(viewer) && !find("#nav:popover-open"))
      tile = link(viewer)
      tile.focus()
      tile.click()
    },
    async viewer() {
      await wait("image and referring artifact", () => {
        const img = find("dialog[open] img")
        return location.pathname === viewer && img?.naturalWidth > 0 && (mobile || link(first, "dialog[open]"))
      })
      if (mobile) {
        const details = visible('dialog[open] button[aria-label="Details"]')[0]
        check(details, "missing image details")
        details.focus()
        details.click()
        await wait("image details sheet", () => link(first, ".sheet"))
        visible('.sheet button[aria-label="Close"]')[0].click()
        await wait("image details closed", () => !visible('.sheet').length)
      }
      check(tile.isConnected && find("dialog[open]").contains(document.activeElement), "viewer lost grid or focus")
    },
    async grid() {
      await wait("return focus to original media tile", () => location.pathname === "/media" &&
        !find("dialog[open]") && tile === link(viewer) && document.activeElement === tile)
    },
  }
}
