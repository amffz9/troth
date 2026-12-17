// Actions of the window itself, which its keys and its list of actions share.
import { refreshServer } from "./connectionActions";
import { focusSoon } from "./focus";
import { refetchConnections } from "./heldViews";
import { openDetails } from "./lookupActions";
import { loadNames } from "./nameActions";
import { readObject } from "./objectActions";
import { runQuery } from "./queryActions";
import { findInEditor, focusEditor } from "./sqleditor";
import { activeTab, changed, currentTarget, state } from "./store";

export function focusTree() {
  document.getElementById("tree")?.focus();
}

export function focusPage() {
  if (activeTab()?.kind === "query") focusEditor();
  else document.getElementById("panel")?.focus();
}

export function focusFilter() {
  document.getElementById("filter")?.focus();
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

/** The large parts of the window, in the order F6 visits them. */
const regions = ["tree", "panel", "details"];

export function goToNextRegion(direction: 1 | -1) {
  const shown = regions.map((id) => document.getElementById(id)).filter((region) => region !== null);
  const at = shown.findIndex((region) => region.contains(document.activeElement));
  const from = at < 0 && direction < 0 ? 0 : at;
  shown[(from + direction + shown.length) % shown.length]?.focus();
}
