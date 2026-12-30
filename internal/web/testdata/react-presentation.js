() => {
  addEventListener("pageshow", () => pilotShown("ready"))
  const find = selector => document.querySelector(selector)
  const param = name => new URLSearchParams(location.search).get(name)
  const check = (ok, message) => {
    if (!ok) throw new Error(message + " at " + location.href + " " + document.body.innerText.slice(0, 180))
  }
  const wait = async (message, ready) => {
    const end = performance.now() + 5000
    while (!ready()) {
      check(performance.now() < end, message)
      await new Promise(resolve => requestAnimationFrame(resolve))
    }
  }
  const sourceLoaded = () => performance.getEntriesByType("resource").some(entry =>
    /^\/_\/api\/v1\/artifacts\/[^/]+\/source$/.test(new URL(entry.name).pathname))

  let frame, instance, report
  addEventListener("message", event => {
    if (event.source === find("main iframe")?.contentWindow && event.origin === "null" &&
        event.data?.type === "test:environment") report = event.data
  })
  const stable = () => {
    check(frame?.isConnected && frame === find("main iframe") && instance === report.instance,
      "sandbox was replaced or reloaded")
    check(!find("#frame-only"), "authored HTML escaped into the app")
  }
  const environment = async (scheme, motion) => {
    await wait("sandbox environment " + scheme, () =>
      report?.scheme === scheme && report.motion === String(motion))
    const root = document.documentElement
    check(report.isolated, "sandbox reached parent DOM, cookies, storage or referrer")
    check(root.dataset.scheme === scheme && report.accent &&
      report.accent === getComputedStyle(root).getPropertyValue("--color-accent").trim(),
      "kit did not receive the parent theme")
  }
  return {
    reader() {
      check(find("#root"), "expected the signed-in React reader")
    },
    async sandbox(id) {
      await environment("light", false)
      frame = find("main iframe")
      instance = report.instance
      check(frame.src === location.origin + "/_/artifacts/" + id && !frame.hasAttribute("srcdoc") &&
        frame.sandbox.value === "allow-scripts" && frame.contentDocument === null,
        "expected opaque artifact document")
      stable()
      check(!sourceLoaded(), "sandbox eagerly fetched source")
    },
    async focus(enabled) {
      await wait("toggle focus", () => document.body.hasAttribute("data-focus") === enabled &&
        (param("focus") === "1") === enabled)
      stable()
    },
    async source() {
      await wait("open HTML source", () => param("view") === "source" &&
        find("dialog:modal")?.innerText.includes("test:environment"))
      check(sourceLoaded(), "missing source API request")
      stable()
    },
    async closed() {
      await wait("close source", () => !param("view") && !find("dialog:modal"))
      stable()
    },
    async updated() {
      await environment("dark", true)
      stable()
    },
    async deck() {
      await wait("deep link to second slide", () =>
        find('a[href="#slide-2"][aria-current="location"]') && find("#slide-2")?.checkVisibility())
      const present = [...document.querySelectorAll("button")].find(button =>
        button.textContent.trim() === "Present" && button.checkVisibility())
      check(present, "missing Present control")
      present.focus({preventScroll: true})
    },
    async slide(n) {
      await wait("present slide " + n, () =>
        location.hash === "#slide-" + n && find("main progress")?.value === n &&
        find("#slide-" + n)?.checkVisibility() &&
        [...document.querySelectorAll("section[id^=slide-]")].filter(slide => slide.checkVisibility()).length === 1)
      check(find('button[aria-label="Next slide"]')?.disabled === (n === 3), "wrong slide boundary")
    },
    async exit() {
      find('button[aria-label="Exit presentation"]').click()
      await wait("return to last slide in reader", () => !document.fullscreenElement &&
        find("#slide-2")?.checkVisibility() && find("#slide-3")?.checkVisibility() &&
        find('a[href="#slide-3"][aria-current="location"]') && document.activeElement.textContent.trim() === "Present")
    },
    async diagram() {
      const zoom = () => find('button[aria-label="Zoom in"]')
      await wait("diagram zoom controls", () => zoom()?.checkVisibility())
      const svg = find('[role="region"][aria-label="Routing diagram"] svg')
      check(svg?.textContent.includes("Dispatch"), "missing rendered Mermaid content")
      const width = () => svg.getBoundingClientRect().width
      const level = () => parseInt(find('output[aria-label="Zoom level"]').value, 10)
      const before = width(), initial = level()
      zoom().click()
      await wait("zoom enlarged the diagram", () => width() > before && level() > initial)
      find('button[title="Fit diagram"]').click()
      await wait("fit restored the diagram", () => width() <= before && level() <= initial &&
        find('button[aria-label="Zoom out"]').disabled)
    },
  }
}
