const root = document.documentElement;

addEventListener("message", (event) => {
  const html = document.querySelector("#artifact");
  const markdown = document.querySelector(".post-component__frame");
  const frame = [html, markdown].find((candidate) => candidate?.contentWindow === event.source);
  if (!frame || event.origin !== "null" || event.data?.type !== "arto:fixture") return;
  const kind = frame === html ? "html" : "markdown";
  if (event.data.kind !== kind) return;
  frame.dataset.boundary = JSON.stringify(event.data.result);
});

addEventListener("securitypolicyviolation", (event) => {
  root.dataset.policyViolation = [event.effectiveDirective, event.blockedURI].join(" ");
});
const artifact = document.querySelector("#artifact");
const hello = () => artifact?.contentWindow?.postMessage({ type: "arto:fixture:hello" }, "*");
artifact?.addEventListener("load", hello);
hello();

root.dataset.fixtureModule = "loaded";
const interactive = document.querySelector("[data-probe-module]");
if (interactive) {
  const runtime = await import(interactive.dataset.probeModule);
  runtime.enhanceComponents(interactive);
}
