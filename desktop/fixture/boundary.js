(() => {
  const blocked = (read) => {
    try {
      read();
      return false;
    } catch {
      return true;
    }
  };
  const button = document.querySelector("#count");
  button.addEventListener("click", () => { button.textContent = "Count: 1"; });
  button.click();

  // On a custom scheme WebKit may return an empty cookie string instead
  // of throwing. Either result denies cookie storage to the frame.
  const cookies = () => {
    try {
      document.cookie = "arto_fixture_frame=marker; Path=/";
      return document.cookie === "";
    } catch (error) {
      return error.name === "SecurityError";
    }
  };
  const report = {
    interactive: button.textContent === "Count: 1",
    parentDOM: blocked(() => parent.document.body),
    cookies: cookies(),
    storage: blocked(() => localStorage.getItem("fixture")),
    nativeAPI: typeof window.mygo === "undefined" && blocked(() => parent.mygo),
    agentFetch: false,
    cspConnect: false,
    environment: Boolean(document.documentElement.dataset.scheme),
  };
  let fetched = false;
  const publish = () => {
    if (fetched) parent.postMessage({ type: "arto:fixture", kind: fixtureKind, result: report }, "*");
  };
  addEventListener("message", (event) => {
    if (event.source === parent && event.data?.type === "arto:fixture:hello") publish();
  });
  addEventListener("arto:environment", () => {
    report.environment = Boolean(document.documentElement.dataset.scheme);
    publish();
  });
  addEventListener("securitypolicyviolation", (event) => {
    if (event.effectiveDirective === "connect-src") {
      report.cspConnect = true;
      publish();
    }
  });
  fetch("mygo://localhost/mcp", { method: "POST", credentials: "omit" })
    .catch(() => { report.agentFetch = true; })
    .finally(() => { fetched = true; publish(); });
})();
