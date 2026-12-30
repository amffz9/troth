// Actions of the window itself, which its keys and its list of actions share.
import { refreshServer } from "./connectionActions";
import { focusSoon } from "./focus";
import { explorerIsOverlay } from "./layout";
import { refetchConnections } from "./heldViews";
import { openDetails } from "./lookupActions";
import { loadNames } from "./nameActions";
import { readObject } from "./objectActions";
import { activate, openTab } from "./opentabs";
import { runQuery } from "./queryActions";
import { findInEditor, focusEditor } from "./sqleditor";
import { activeTab, changed, currentTarget, state } from "./store";

export function focusTree() {
  if (explorerIsOverlay() && !state.explorerOpen) return toggleExplorer();
  document.getElementById("tree")?.focus();
}

/** Shows or hides the explorer where a narrow window has no room for it beside the page. */
export function toggleExplorer() {
  state.explorerOpen = !state.explorerOpen;
  changed();
  focusSoon(() => document.getElementById(state.explorerOpen ? "tree" : "panel"));
}

export function focusPage() {
  if (activeTab()?.kind === "query") focusEditor();
  else document.getElementById("panel")?.focus();
}

export function focusFilter() {
  if (explorerIsOverlay()) {
    state.explorerOpen = true;
    changed();
  }
  focusSoon(() => document.getElementById("filter"));
}

/** Shows every name again, and goes back to the rows. */
export function closeFilter() {
  state.filter = "";
  changed();
  focusTree();
}

/** Finds in the text that is open, or else filters the explorer. */
export function find() {
  const tab = activeTab();
  if (state.area === "content" && tab?.kind === "query") return findInEditor();
  if (state.area === "content" && tab?.kind === "settings") return findSetting();
  if (state.area !== "content" || tab?.kind !== "object" || tab.sub !== "source") return focusFilter();
  tab.find ??= "";
  changed();
  focusSoon(() => document.getElementById("find"));
}

export function toggleDetails() {
  if (!state.detailsOpen) return openDetails();
  state.detailsOpen = false;
  changed();
}

/** Reads what is open, or what is selected in the explorer, again. A query runs. */
export function refreshCurrent() {
  const tab = activeTab();
  if (state.area === "content" && tab?.kind === "object") return void readObject(tab);
  if (state.area === "content" && tab?.kind === "query") return void runQuery(tab);
  const target = currentTarget();
  if (!target) void refetchConnections();
  else if (target.db) void loadNames(target.profile, target.db);
  else void refreshServer(target.profile);
}

export const ABOUT_SECTION = "settings-about";

/** The settings, at what Troth says about itself. */
export const openAbout = () => showSettings(() => document.getElementById(ABOUT_SECTION));

/**
 * Opens the settings at one of their parts, chosen once they are drawn, and
 * moves the focus there. A search that hides the part is cleared first.
 */
export function showSettings(choose: () => HTMLElement | null | undefined) {
  openSettings();
  if (choose()?.closest("[hidden]")) searchSettings("");
  // The page is drawn after this call returns, so the part may not be there yet.
  requestAnimationFrame(() =>
    requestAnimationFrame(() => {
      const part = choose();
      part?.focus({ preventScroll: true });
      (part?.closest("section") ?? part)?.scrollIntoView({ block: "start" });
    }),
  );
}

export function searchSettings(text: string) {
  state.settingsSearch = text;
  changed();
}

export function openSettings() {
  const id = "settings";
  if (state.tabs.some((tab) => tab.id === id)) activate(id);
  else openTab({ id, kind: "settings" });
}

export const SETTINGS_SEARCH = "settings-search";

/** Opens the settings with the cursor in their search. */
export function findSetting() {
  openSettings();
  const box = () => document.getElementById(SETTINGS_SEARCH) as HTMLInputElement | null;
  focusSoon(box, 2); // the page is drawn after this call returns
  requestAnimationFrame(() => requestAnimationFrame(() => box()?.select()));
}

/** The large parts of the window, in the order F6 visits them. */
const regions = ["tree", "panel", "details"];

export function goToNextRegion(direction: 1 | -1) {
  const shown = regions
    .map((id) => document.getElementById(id))
    .filter((region) => region?.checkVisibility({ visibilityProperty: true }));
  const at = shown.findIndex((region) => region!.contains(document.activeElement));
  const from = at < 0 && direction < 0 ? 0 : at;
  shown[(from + direction + shown.length) % shown.length]?.focus();
}
