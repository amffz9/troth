// The open tabs: opening, keeping and closing them. Each tab belongs to a
// place, a database or a connection, and only the tabs of one place are side by
// side, so that two tables of the same name in two databases never are.
import { invoke } from "./bridge";
import { focusSoon } from "./focus";
import { ask } from "./questions";
import { MOST_CLOSED, rememberClosed, saveQueriesNow } from "./savedQueries";
import { EDITOR_ID } from "./sqleditor";
import { explainBackground, knowsBackground } from "./background";
import { activeTab, changed, isOpen, placeId, type QueryTab, state, type Tab, tabPlace } from "./store";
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

export const isPreview = (tab: Tab) => "isPreview" in tab && tab.isPreview;

/** Adds a tab and shows it. A preview takes the place of the one before it. */
export function openTab(tab: Tab, at = state.tabs.length) {
  const previewBefore = isPreview(tab)
    ? tabsIn(placeOfTab(tab)).find((open) => open.kind === tab.kind && isPreview(open))
    : undefined;
  if (previewBefore?.kind === "query" && isUnfinished(previewBefore)) {
    keepTab(previewBefore);
    state.tabs.splice(at, 0, tab);
  } else if (previewBefore) {
    leavingPage();
    state.recent = state.recent.filter((item) => item !== previewBefore);
    letGo(previewBefore, false);
    state.tabs.splice(state.tabs.indexOf(previewBefore), 1, tab);
  } else state.tabs.splice(at, 0, tab);
  activate(tab.id);
}

export function activate(id: string, focusRow?: "tabs" | "places") {
  leavingPage();
  state.active = id;
  state.area = "content";
  changed();
  if (focusRow)
    focusSoon(() =>
      document.querySelector<HTMLElement>(focusRow === "tabs" ? ".tab.on [role=tab]" : ".place.here"),
    );
  else focusPageSoon();
}

/** Goes to a place, and there to the tab that was used last. */
export function goToTabsOf(place: string, stayInRow = false) {
  const tab = usedLast(tabsIn(place));
  if (tab) activate(tab.id, stayInRow ? "places" : undefined);
}

/** Makes a preview stay. */
export function keepTab(tab: Tab) {
  if (!("isPreview" in tab) || !tab.isPreview) return;
  tab.isPreview = false;
  changed();
}

export function focusPageSoon() {
  focusSoon(() => {
    if (state.palette) return null; // opened meanwhile, and it keeps the focus
    const tab = activeTab();
    if (tab?.kind === "connection" && tab.focus) return null; // the form focuses its own field
    return document.getElementById(tab?.kind === "query" ? EDITOR_ID : "panel");
  });
}

// ---- closing -------------------------------------------------------------------

export function closeTab(tab: Tab | undefined) {
  if (tab) closeTabs([tab]);
}

/**
 * Closes tabs at the user's request. They can be opened again (reopenClosed in
 * reopen.ts). An open transaction would be rolled back, so that is asked first.
 */
export function closeTabs(tabs: Tab[]) {
  const unfinished = tabs.filter((tab): tab is QueryTab => tab.kind === "query" && isUnfinished(tab));
  if (unfinished.length) askToDiscard(unfinished, () => closeAtOnce(tabs.filter(isOpen)));
  else closeAtOnce(tabs);
}

/**
 * The program asks before the window closes, or before it ends: texts are
 * saved, an open transaction would be rolled back, and what runs would stop.
 */
export async function askToCloseWindow(ends: boolean) {
  await saveQueriesNow();
  const closeWindow = () => void invoke("closeWindow", { ends });
  const unfinished = state.tabs.filter((tab): tab is QueryTab => tab.kind === "query" && isUnfinished(tab));
  const isChanging = state.runningChanges.size > 0;
  if (unfinished.length)
    askToDiscard(unfinished, isChanging ? () => askToStopChanges(closeWindow) : closeWindow);
  else if (isChanging) askToStopChanges(closeWindow);
  else if (ends || state.background?.staysRunning === false || knowsBackground()) closeWindow();
  else explainBackground(closeWindow);
}

export const isUnfinished = ({ held, startingRun }: QueryTab) =>
  !!startingRun || !!held?.transaction.open || held?.run?.state === "running";

function askToDiscard(queries: QueryTab[], run: () => void) {
  const titles = queries.map((query) => query.title).join(", ");
  const hasChanges = queries.some(({ held }) => held?.transaction.open);
  ask({
    title: hasChanges ? `${titles}: a transaction is open` : `${titles}: a statement is running`,
    text: hasChanges
      ? "Closing rolls it back. What was changed in it is not kept."
      : "Closing stops it. What it has changed until then may be kept or not.",
    safe: "Keep it open",
    answer: { label: hasChanges ? "Roll back and close" : "Stop and close", run },
    stillOpen: () => queries.some((query) => isOpen(query) && isUnfinished(query)),
  });
}

function askToStopChanges(run: () => void) {
  const titles = [...state.runningChanges].map((tab) => tab.title).join(", ");
  ask({
    title: `${titles}: a change is being made`,
    text: "Closing stops it. What the server has not committed by then is rolled back.",
    safe: "Keep it open",
    answer: { label: "Stop and close", run },
    stillOpen: () => state.runningChanges.size > 0,
  });
}

function closeAtOnce(tabs: Tab[]) {
  for (const tab of tabs) {
    state.closed.push({ tab, index: state.tabs.indexOf(tab) });
    if (state.closed.length > MOST_CLOSED) state.closed.shift();
    if (tab.kind === "query") rememberClosed(tab);
    letGo(tab);
  }
  removeTabs((tab) => tabs.includes(tab));
  if (state.active) focusPageSoon();
  else document.getElementById("tree")?.focus();
}

/** Closes tabs that are not to be opened again, nor their texts kept: see forgetQueriesOf. */
export function dropTabs(tabs: Tab[]) {
  tabs.forEach((tab) => letGo(tab));
  removeTabs((tab) => tabs.includes(tab));
}

/** Tells the core that nobody looks at it any more, so that it need not keep it. */
function letGo(tab: Tab, discard = true) {
  if (tab.kind === "object") void invoke("closeObject", { profile: tab.profile, key: tab.key });
  if (tab.kind === "query" && tab.query !== undefined) {
    const closing = invoke("closeQuery", { query: tab.query, discard });
    if (!discard) {
      void closing.then(({ error }) => {
        if (!error || state.tabs.includes(tab)) return;
        tab.isPreview = false;
        state.tabs.push(tab);
        changed();
      });
      return;
    }
    Object.assign(tab, { query: undefined, held: undefined }); // only the text can come back
  }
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
export function goToNextTab(direction: 1 | -1, stayInRow = false) {
  const active = activeTab();
  if (!active) return;
  const row = tabsIn(placeOfTab(active));
  activate(
    row[(row.indexOf(active) + direction + row.length) % row.length].id,
    stayInRow ? "tabs" : undefined,
  );
}
