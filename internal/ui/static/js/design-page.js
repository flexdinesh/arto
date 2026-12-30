// Mounts the design viewer on the page for readers who are not signed in and
// keeps what it shows in the address.
import { mountDesign } from "./design-viewer.js";

const root = document.querySelector("[data-design]");
const icons = document.querySelector("[data-design-icons]");
if (root instanceof HTMLElement && icons) {
  const query = new URLSearchParams(location.search);
  mountDesign(root, {
    ...JSON.parse(root.dataset.design ?? "{}"),
    icons,
    view: Object.fromEntries(query),
    onChange(view) {
      const url = new URL(location.href);
      for (const [key, value] of Object.entries(view)) {
        if (value) url.searchParams.set(key, value);
        else url.searchParams.delete(key);
      }
      history.replaceState(history.state, "", url);
    },
  });
}
