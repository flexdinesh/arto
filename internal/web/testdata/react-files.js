chunks => {
  addEventListener("pageshow", () => pilotShown("ready"))
  const find = selector => document.querySelector(selector)
  const all = selector => [...document.querySelectorAll(selector)]
  const param = key => new URLSearchParams(location.search).get(key)
  const check = (ok, message) => {
    if (!ok) throw new Error(message + " at " + location.href + " " +
      all('[role="alert"],[role="status"]').map(e => e.innerText).join(" ").slice(0, 200))
  }
  const wait = async (message, ready) => {
    const end = performance.now() + 5000
    while (!ready()) {
      check(performance.now() < end, message)
      await new Promise(resolve => requestAnimationFrame(resolve))
    }
  }
  function isolated(...expected) {
    check(find("#root main"), "expected React")
    const paths = performance.getEntriesByType("resource").map(e => new URL(e.name).pathname)
    for (const [name, path] of Object.entries(chunks)) {
      check(paths.includes(path) === expected.includes(name), "unexpected chunk set for " + name)
    }
    check(paths.some(path => /^\/_\/api\/v1\/artifacts\/[^/]+\/source$/.test(path)) ===
      expected.includes("source"), "unexpected source request")
  }
  const rows = () => all('[role="grid"] tbody tr')
  const children = () => all('[role="treeitem"][aria-level="3"][aria-posinset]')
  const lines = () => all("[data-line]").map(e => e.dataset.line)
  let libraryPath, readerURL, selection
  return {
    async library(path) {
      libraryPath = path
      const link = () => all("main a[href]").find(a => a.pathname === path && a.checkVisibility())
      await wait("CSV link", link)
      isolated()
      link().focus()
    },
    async csv() {
      await wait("CSV sheet", () => rows().length && find('[role="grid"][aria-busy="false"]'))
      check(location.pathname === libraryPath && param("from") === "type=csv", "lost library navigation")
      isolated("csv")
      check(rows().length === 32 && find('[role="grid"]').ariaRowCount === "97", "unbounded sheet")
      const cells = rows()[0].querySelectorAll("td")
      check(cells[0].textContent === "00017" && cells[1].textContent === "雪, <img>" &&
        !find('[role="grid"] img'), "lossy CSV cells")
      rows().at(-1).querySelector("td button").focus()
    },
    async nextRow() {
      await wait("arrow through row boundary", () => rows()[0]?.ariaRowIndex === "34" &&
        document.activeElement === rows()[0].querySelector('td[aria-selected="true"] button'))
      check(rows().length === 32, "CSV window grew")
      readerURL = location.href
      selection = document.activeElement
    },
    async txt() {
      await wait("TXT page", () => lines().length)
      isolated("text")
      check(lines().length === 96 && find("[data-file-text]").textContent === "雪 <img>" &&
        !find("[data-line] img") && !lines().includes("97"), "TXT page boundary or escaping")
      find('button[aria-label="Find"]').click()
      await wait("file search focus", () => document.activeElement.matches('input[type="search"]'))
    },
    async match() {
      await wait("worker search past first page", () =>
        find('[data-line="98"] mark')?.textContent === "needle")
      check(lines().join() === "98", "TXT search retained previous page")
    },
    async log() {
      await wait("log page", () => lines().length)
      isolated("text")
      check(lines().length === 96 && !lines().includes("97"), "unbounded log")
      find('button[aria-label="Levels"]').click()
      const info = () => all("fieldset label").find(e => e.textContent.includes("INFO"))
      await wait("log levels", info)
      const input = info().querySelector("input")
      input.click()
      input.form.querySelector('button[type="submit"]').focus()
    },
    async filtered() {
      await wait("worker level filter across pages", () => lines().join() === "1,97")
      check(find('[data-line="97"] [data-file-text]').textContent === "ERROR last⟦U+202E⟧",
        "unescaped log control")
    },
    async json() {
      await wait("expanded JSON", () => children().length === 200)
      isolated("json")
      check(find('[role="tree"]').textContent.includes('"big": 9007199254740993,') &&
        !find('[role="treeitem"][aria-expanded="false"]'), "lossy or folded JSON")
      find('[role="treeitem"][tabindex="0"]').focus()
    },
    async lastChild() {
      await wait("JSON next children", () => children().length === 241 &&
        children()[200] === document.activeElement)
      check(children().at(-1).textContent === "-0", "lost negative zero")
      readerURL = location.href
      selection = document.activeElement
    },
    async source(format) {
      const code = () => find("dialog:modal pre code")?.textContent
      await wait("source over reader", () => param("view") === "source" && code())
      if (format === "json") {
        await wait("JSON source tools", () => performance.getEntriesByType("resource").some(e => new URL(e.name).pathname === chunks["json/source"]))
        isolated("json", "source", "json/source")
      }
      else isolated("csv", "source")
      check(param("file_version") === "1" && find("dialog:modal").contains(document.activeElement),
        "source missing version or focus")
      if (format === "csv") {
        check(code() === 'id,note\n00017,"雪, <img>"\n' + "row,middle\n".repeat(94) &&
          !find("dialog pre img"), "CSV first source page")
        find('dialog nav[aria-label="Source pages"] a').click()
        await wait("CSV last source page", () => code() === "last,record\n" && param("offset"))
        check(param("file_version") === "1" && param("from") === "type=csv", "lost source context")
      } else {
        check(code() === '{"big":9007199254740993,"items":[' + "0,".repeat(240) + "-0]}\n",
          "JSON source changed tokens")
      }
    },
    async back(format) {
      await wait("Back restores reader", () => readerURL === location.href && !find("dialog:modal") &&
        selection === document.activeElement)
      check(selection.isConnected && selection.closest(format === "csv" ? '[role="grid"]' : '[role="tree"]'),
        "lost reader state on Back")
    },
    async image() {
      await wait("decoded preview", () => find('[aria-label="Image canvas"] img[src$="/preview"]')?.naturalWidth)
      isolated("image")
      check(find("[data-image-poster]").alt === "A test figure" && !find('img[src$="/detail"]'),
        "missing alternative or eager detail")
      find('[aria-label="Image canvas"]').focus()
    },
    async detail() {
      await wait("actual size", () => {
        const img = find('[data-image-stage] img[src$="/detail"]')
        return img?.naturalWidth === 128 && img.naturalHeight === 64 && img.checkVisibility() &&
          find('[data-image-action="actual"]').ariaPressed === "true"
      })
    },
    async fit() {
      await wait("restore fitted preview", () => find("[data-image-poster]").checkVisibility() &&
        find('[data-image-action="fit"]').ariaPressed === "true")
    },
    async download(path, original) {
      check(location.pathname === path, "changed artifact")
      find('button[aria-label="More actions"]').click()
      const link = () => all("a[download]").find(a => a.checkVisibility() && a.pathname === original)
      await wait("versioned download link", link)
      link().focus()
    },
  }
}
