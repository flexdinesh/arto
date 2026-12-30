(() => {
  // This script runs only in the top frame. The document paths used by
  // authored content can also be visited directly, so exclude them here.
  if (window !== window.top || location.protocol !== "mygo:" || location.host !== "localhost" ||
      location.pathname.startsWith("/_/") || location.pathname.startsWith("/static/")) return;

  const key = "__ARTO_BROWSER_TOKEN__";
  window.addEventListener("click", (event) => {
    if (!event.isTrusted || event.defaultPrevented || event.button !== 0) return;
    const link = event.target instanceof Element ? event.target.closest("a[href]") : null;
    if (!link) return;

    const target = new URL(link.href);
    if (target.protocol === "mygo:" && target.host === "localhost") {
      if (link.hasAttribute("download")) {
        // Let the reader's confirmation run first. Only a trusted, uncanceled
        // click on the top-level reader may ask the shell to save its file.
        event.preventDefault();
        const intent = new URL("/_desktop/download", location.href);
        intent.searchParams.set("key", key);
        intent.searchParams.set("from", location.pathname);
        intent.searchParams.set("url", target.href);
        location.assign(intent.href);
      } else if (link.target === "_blank") link.target = "_self";
      return;
    }
    if (target.protocol !== "http:" && target.protocol !== "https:") return;
    event.preventDefault();
    // The native navigation policy consumes this request. WebKit never
    // loads the URL or exposes a shell API to the page.
    const intent = new URL("/_desktop/open", location.href);
    intent.searchParams.set("key", key);
    intent.searchParams.set("url", target.href);
    location.assign(intent.href);
  });

  document.addEventListener("DOMContentLoaded", () => {
    if (document.querySelector("#main, #root") && location.search.includes("_arto_navigation=")) {
      const url = new URL(location.href);
      url.searchParams.delete("_arto_navigation");
      history.replaceState(history.state, "", url.href);
    }
  });
})();
