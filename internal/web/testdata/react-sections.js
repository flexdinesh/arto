(team, page, bob) => {
  addEventListener("pageshow", () => pilotShown("ready"))
  // pilotBrowser fails on console errors, including violations before React mounts.
  addEventListener("securitypolicyviolation", event => {
    console.error("CSP violation", location.pathname, event.effectiveDirective, event.blockedURI)
  })

  const find = selector => document.querySelector(selector)
  const visible = selector => [...document.querySelectorAll(selector)].find(el => el.checkVisibility())
  const mobile = matchMedia("(max-width: 63.999rem)").matches
  const home = team.slice(0, team.length - "settings".length)
  const check = (ok, message) => {
    if (!ok) throw new Error(message + " at " + location.href + " " + document.body.innerText.slice(0, 180))
  }
  const wait = async (what, ready) => {
    const end = performance.now() + 5000
    while (!ready()) {
      check(performance.now() < end, what)
      await new Promise(resolve => requestAnimationFrame(resolve))
    }
    await document.fonts.ready
    await new Promise(resolve => requestAnimationFrame(resolve))
    check(document.documentElement.scrollWidth <= innerWidth, "page overflows the viewport")
  }
  const focus = selector => {
    const el = visible(selector)
    check(el, "missing " + selector)
    el.focus()
    check(document.activeElement === el, "could not focus " + selector)
    return el
  }
  const link = path => 'main nav a[href="' + path + '"]'
  const section = async (path, content) => {
    await wait(path, () => location.pathname === path && visible(link(path) + '[aria-current="page"]') && visible(content))
    check(find("body[data-section] #root main"), "missing strict React document")
  }
  const start = () => { sessionStorage.sectionStart = performance.timeOrigin }
  const sameDocument = () => check(sessionStorage.sectionStart === String(performance.timeOrigin),
    "unexpected document navigation")
  const tab = async (path, content) => {
    focus(link(path)).click()
    await section(path, content)
    sameDocument()
  }
  const navigation = async () => {
    await wait("navigation", () => visible('#nav button[popovertarget="account-menu"]'))
  }
  const account = async () => {
    if (mobile) {
      focus('button[aria-label^="Account for"]').click()
      await wait("account actions", () => visible("#account-menu:popover-open") || visible('.sheet a[href="/settings"]'))
      return
    }
    await navigation()
    focus('#nav button[popovertarget="account-menu"]').click()
    await wait("account menu", () => visible("#account-menu:popover-open"))
  }
  const settingsLink = () => mobile && visible('.sheet a[href="/settings"]')
    ? '.sheet a[href="/settings"]'
    : '#account-menu a[href="/settings"]'
  const profile = 'form[action="/settings/profile"] input[name="display_name"]'
  const defaults = 'form[action="' + team + '/defaults"]'
  const invite = 'form[action="' + team + '/invites"]'
  const settings = '#account-menu a[href="/settings"]'
  const adminTeam = async () => {
    await section(team, invite)
    sameDocument()
    check(find("main").innerText.includes("alice@example.com"), "team admin missing member email")
  }

  return {
    async editProfile() {
      await section("/settings", profile)
      check(find(profile).value === "Alice Reader", "wrong profile")
      focus(profile).select()
    },
    async member() {
      await section("/settings", profile)
      check(find(profile).value === "Alice Updated", "profile change lost after redirect")
      check(!find('#account-menu a[href="/admin"]'), "member offered instance administration")
      start()
      await tab(team, defaults)
      const roster = find("main").innerText
      check(roster.includes("Bob Other") && !roster.includes("bob@example.com") && !find(invite),
        "incorrect member roster or privileges")
    },
    async recent() {
      if (mobile) {
        const back = visible('main a.section-back')
        check(back, "missing section back")
        back.click()
        await wait("library", () => location.pathname === home && visible('.tabbar'))
        focus('.tabbar a[aria-label="Search artifacts"]')
        return
      }
      await navigation()
      const recent = '#nav [aria-label="Recent"] a[href="' + page + '"]'
      await wait("recent artifact", () => visible(recent))
      focus(recent)
    },
    async searchRecent() {
      const recent = 'main a[href="' + page + '"]'
      await wait("search page recent artifact", () => location.pathname === home + "search" && visible(recent))
      focus(recent)
    },
    async reader() {
      await wait("reader", () => location.pathname === page &&
        find("#root main article")?.innerText.includes("Private reading marker"))
      check(!document.body.hasAttribute("data-section") && sessionStorage.sectionStart !== String(performance.timeOrigin),
        "reader stayed in the strict document")
      if (mobile) {
        const back = visible('main a[aria-label="Back to artifacts"]')
        check(back, "missing reader back")
        back.click()
        await wait("library", () => location.pathname === home && visible('.tabbar'))
      }
      await account()
      start()
      focus(settingsLink())
    },
    async logout() {
      await section("/settings", profile)
      check(sessionStorage.sectionStart !== String(performance.timeOrigin), "settings stayed in the reader document")
      await account()
      focus('[data-theme-set="dark"]').click()
      await wait("dark theme", () => document.documentElement.dataset.scheme === "dark" &&
        visible('[data-theme-set="dark"][aria-pressed="true"]'))
      const scope = mobile && visible('.sheet') ? '.sheet' : '#account-menu'
      focus(scope + ' form[action="/logout"] button[type="submit"]')
    },
    signedOut() {
      check(location.pathname === "/login" && !find("#root") && visible('form[action="/login"]'),
        "expected server-rendered login")
    },
    login() {
      this.signedOut()
      check(find('form[action="/login"] input[name="next"]')?.value === "/admin/users", "lost admin return path")
      focus('input[name="email"]').value = "admin@example.com"
      focus('input[name="password"]')
    },
    async promote() {
      const submit = 'form[action="/admin/users/' + bob + '/make-admin"] button[type="submit"]'
      await section("/admin/users", submit)
      check(document.documentElement.dataset.theme === "dark", "theme lost on navigation")
      focus(submit)
    },
    async admin() {
      await section("/admin/users", 'button[aria-label="Remove admin: Bob Other"]')
      start()
      await tab("/admin/settings", 'input[name="password_signup"]')
      await account()
      focus(settingsLink()).click()
      await section("/settings", profile)
      sameDocument()
      check(find("#account-email").value === "admin@example.com", "previous account still visible")
      await tab(team, defaults)
      await adminTeam()
      await tab("/settings/notifications", "#device-heading")
    },
    backToTeam: adminTeam,
    inviteMember() {
      focus(invite + " input[name=email]").value = "bob@example.com"
    },
    async refusedInvite() {
      await section(team, invite)
      const field = find(invite + " input[name=email]")
      check(field.value === "bob@example.com", "refused invitation lost its address")
      check(document.activeElement === field && field.ariaInvalid === "true", "refused field not focused")
      check(document.getElementById(field.id + "-error")?.checkVisibility(), "missing reason")
      check(!find("#new-link") && !find("#form-response"), "unexpected form response")
      field.select()
    },
    async newLink() {
      await section(team, "#new-link")
      check(find("#new-link").value.startsWith("https://blog.example/join/"), "missing invitation link")
      check(find(invite + " input[name=email]").value === "", "invited address left in the form")
      check(!find("#form-response"), "link left in the document")
    },
    async linkGone() {
      await section(team, invite)
      check(!find("#new-link") && !document.body.innerText.includes("/join/"), "link shown again")
      check([...document.querySelectorAll("main li, main tr")].filter(el => el.innerText.includes("new@example.com")).length === 1,
        "invitation posted again")
    },
  }
}
