// The open tabs: opening, keeping and closing them. Each tab belongs to a
// place, a database or a connection, and only the tabs of one place are side by
// side, so that two tables of the same name in two databases never are.
import { invoke } from "./bridge";
import { focusSoon } from "./focus";
import { activeTab, changed, placeId, state, type Tab, tabPlace } from "./store";
import { leavingPage } from "./trail";

/** The place a tab stands in, as text: its database, its connection, or Troth itself. */
export function placeOfTab(tab: Tab): string {
  const place = tabPlace(tab);
  return placeId(place && { profile: place.profile, db: place.db });
}

export const tabsIn = (place: string) => state.tabs.filter((tab) => placeOfTab(tab) === place);

/** The places that have something open, in the order they were first used. */
export const openPlaces = () => [...new Set(state.tabs.map(placeOfTab))];

/** Of some tabs, the one that was used last. */
const usedLast = (tabs: Tab[]) => state.recent.find((tab) => tabs.includes(tab)) ?? tabs[0];

// ---- opening -------------------------------------------------------------------

/** Adds a tab and shows it. A preview takes the place of the one before it. */
export function openTab(tab: Tab, at = state.tabs.length) {
  const previewBefore =
    tab.kind === "object" && tab.isPreview
      ? tabsIn(placeOfTab(tab)).find((open) => open.kind === "object" && open.isPreview)
      : undefined;
  if (previewBefore) {
    leavingPage();
    letGo(previewBefore);
    state.tabs.splice(state.tabs.indexOf(previewBefore), 1, tab);
  } else state.tabs.splice(at, 0, tab);
  activate(tab.id);
}

export function activate(id: string) {
  leavingPage();
  state.active = id;
  state.area = "content";
  changed();
  focusPageSoon();
}

/** Goes to a place, and there to the tab that was used last. */
export function goToTabsOf(place: string) {
  const tab = usedLast(tabsIn(place));
  if (tab) activate(tab.id);
}

/** Makes a preview stay. */
export function keepTab(tab: Tab) {
  if (tab.kind !== "object" || !tab.isPreview) return;
  tab.isPreview = false;
  changed();
}

export function focusPageSoon() {
  focusSoon(() => {
    if (state.palette) return null; // opened meanwhile, and it keeps the focus
    const tab = activeTab();
    if (tab?.kind === "connection" && tab.focus) return null; // the form focuses its own field
    return document.getElementById("panel");
  });
}

// ---- closing -------------------------------------------------------------------

export function closeTab(tab: Tab | undefined) {
  if (tab) closeTabs([tab]);
}

/** Closes tabs at the user's request. They can be opened again (reopenClosed in reopen.ts). */
export function closeTabs(tabs: Tab[]) {
  for (const tab of tabs) {
    state.closed.push({ tab, index: state.tabs.indexOf(tab) });
    letGo(tab);
  }
  removeTabs((tab) => tabs.includes(tab));
  if (state.active) focusPageSoon();
  else document.getElementById("tree")?.focus();
}

/** Tells the core that nobody looks at the object any more, so that it need not keep it. */
function letGo(tab: Tab) {
  if (tab.kind === "object") void invoke("closeObject", { profile: tab.profile, key: tab.key });
  forgetMarks(tab);
}

function forgetMarks(tab: Tab) {
  state.outdated.delete(tab.id);
  state.awaited.delete(tab.id);
  if (tab.kind === "connection") tab.password = "";
}

/**
 * Takes tabs away. If the open one is among them, the tab used last in the same
 * place opens, or else the one used last anywhere.
 */
export function removeTabs(isGone: (tab: Tab) => boolean) {
  const active = activeTab();
  const place = active && placeOfTab(active);
  state.tabs.filter(isGone).forEach(forgetMarks);
  state.tabs = state.tabs.filter((tab) => !isGone(tab));
  state.recent = state.recent.filter((tab) => !isGone(tab));
  if (!activeTab()) {
    const beside = place === undefined ? [] : tabsIn(place);
    state.active = usedLast(beside.length ? beside : state.tabs)?.id ?? null;
  }
  changed();
}

// ---- moving along the row ------------------------------------------------------

/** The next or previous tab of the place that is open, in the order they stand. */
export function goToNextTab(direction: 1 | -1) {
  const active = activeTab();
  if (!active) return;
  const row = tabsIn(placeOfTab(active));
  activate(row[(row.indexOf(active) + direction + row.length) % row.length].id);
}
