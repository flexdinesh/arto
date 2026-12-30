const menu = document.querySelector("details");
const toggle = menu.querySelector("summary");
const dialog = () => document.querySelector("dialog[open]");

function check(ok, detail) {
  if (!ok) throw new Error(detail);
}

async function waitFor(predicate, detail) {
  const deadline = performance.now() + 5000;
  while (!predicate()) {
    check(performance.now() < deadline, detail);
    await new Promise((resolve) => setTimeout(resolve, 10));
  }
}

async function open() {
  toggle.click();
  menu.querySelector("[data-source-open]").click();
  await waitFor(() => dialog()?.textContent.includes("<b>first</b>"), "Source did not open over the page");
  check(location.search === "?view=source" && document.title === "Source", "An open source lost its address or title");
  check(dialog().contains(document.activeElement) && !menu.open, "Focus did not move into the source");
}

async function closed(how) {
  await waitFor(() => !dialog(), how + " did not close the source");
  await waitFor(() => location.search === "" && document.title === "Artifact", how + " did not restore the address and title");
  check(scrollY === 900, how + " moved the page to " + scrollY);
  check(document.activeElement === toggle, how + " did not return focus to the menu");
}

async function exercise() {
  scrollTo(0, 900);
  const entries = history.length;
  await open();
  check(!dialog().querySelector("b"), "Source ran as markup");
  dialog().querySelector("[data-source-step]").click();
  await waitFor(() => dialog().textContent.includes("second"), "The next page did not open in place");
  check(history.length === entries + 1, "Paging added history entries");
  dialog().querySelector("[data-source-close]").click();
  await closed("Close");

  await open();
  dialog().dispatchEvent(new Event("cancel", { cancelable: true })); // Escape
  await closed("Escape");

  await open();
  dialog().click(); // the scrim
  await closed("The scrim");

  await open();
  history.back();
  await closed("Back");
  history.forward();
  await waitFor(() => dialog(), "Forward did not reopen the source");
  history.back();
  await waitFor(() => !dialog(), "Back did not close a reopened source");

  let copied;
  Object.defineProperty(navigator, "clipboard", { value: {
    async write([item]) { copied = await (await item.getType("text/plain")).text(); },
    async writeText(text) { copied = text; },
  } });
  toggle.click();
  const copy = menu.querySelector("[data-copy-file]");
  check(!copy.hidden, "Copy file stayed hidden");
  copy.click();
  await waitFor(() => copied !== undefined, "Copy file did not copy");
  check(copied === "<b>first</b>\r\nsecond", "Copy file changed the source");
}

try {
  await exercise();
  await fetch("/result", { method: "POST", body: JSON.stringify({ passed: true }) });
} catch (error) {
  await fetch("/result", { method: "POST", body: JSON.stringify({ detail: error.message }) });
}
