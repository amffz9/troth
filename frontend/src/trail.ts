// Where the user has been. The window calls noteArrival after every drawing,
// and that alone keeps the explorer, Back and Forward, and the order of Ctrl+Tab
// right, however a page came up. No action has to think of them.
import { changed, conn, placeId, state, type Tab, tabPlace, viewOf } from "./store";
import { followInTree } from "./treestate";

/** How many steps back are kept. */
const LONGEST_TRAIL = 100;

let arrivedAt = "";
/** Ctrl+Tab while Ctrl is held: the tabs to walk through, and how far it went. */
let walk: { tabs: Tab[]; at: number } | undefined;

/** How far each page was scrolled when it was left, by tab id. */
const scrolledTo = new Map<string, number>();

/** How far the open page is still to be scrolled: one that is being read is too short for it at first. */
let scrollsTo: number | undefined;

const page = () => document.getElementById("panel");

/** Called before another page opens. */
export function leavingPage() {
  const element = page();
  if (element && state.active) scrolledTo.set(state.active, scrollsTo ?? element.scrollTop);
}

/** Notices that something else is open than the last time. */
export function noteArrival() {
  const tab = state.tabs.find((open) => open.id === state.active);
  const now = tab ? tab.id + placeId(tabPlace(tab)) : "";
  if (now === arrivedAt) return scrollOn(tab);
  arrivedAt = now;
  scrollsTo = tab && (scrolledTo.get(tab.id) ?? 0);
  if (!tab) return;
  scrollOn(tab);
  followInTree(tab);
  if (!walk) remember(tab); // else the tabs in between are only passed
}

/** Scrolls the page to where it was left, again after each drawing until it is long enough or has been read. */
function scrollOn(tab: Tab | undefined) {
  const element = page();
  if (!tab || !element || scrollsTo === undefined) return;
  element.scrollTo(0, scrollsTo);
  const isThere = element.scrollTop >= scrollsTo - 1; // a screen can round it
  if (isThere || !isBeingRead(tab)) scrollsTo = undefined;
}

const isBeingRead = (tab: Tab) =>
  tab.kind === "object" && (tab.busy || !!tab.sourceBusy || (!viewOf(tab) && !tab.error));

function remember(tab: Tab) {
  state.recent = [tab, ...state.recent.filter((other) => other !== tab)];
  const { steps, at } = state.trail;
  // A step back arrives where the trail already is, perhaps as a newly opened tab.
  if (steps[at]?.id === tab.id) steps[at] = tab;
  else {
    const kept = [...steps.slice(0, at + 1), tab].slice(-LONGEST_TRAIL);
    state.trail = { steps: kept, at: kept.length - 1 };
  }
  changed();
}

// ---- Back and Forward ----------------------------------------------------------

/** Whether a tab can be opened again: its connection must still be there. */
export const canReturnTo = (tab: Tab) => {
  const place = tabPlace(tab);
  return !place || !!conn(place.profile);
};

function stepIndex(direction: 1 | -1): number | undefined {
  const { steps, at } = state.trail;
  // A form that was closed is done with. Only "Reopen closed tab" brings it back.
  const isClosedForm = ({ id, kind }: Tab) =>
    kind === "connection" && !state.tabs.some((tab) => tab.id === id);
  for (let i = at + direction; steps[i]; i += direction)
    if (steps[i].id !== state.active && canReturnTo(steps[i]) && !isClosedForm(steps[i])) return i;
  return undefined;
}

/** What a step back or forward would open. */
export function stepTarget(direction: 1 | -1): Tab | undefined {
  const index = stepIndex(direction);
  return index === undefined ? undefined : state.trail.steps[index];
}

/** Moves along the trail. The caller opens the tab it returns. */
export function takeStep(direction: 1 | -1): Tab | undefined {
  const index = stepIndex(direction);
  if (index === undefined) return undefined;
  leavingPage();
  state.trail.at = index;
  return state.trail.steps[index];
}

// ---- Ctrl+Tab: the tab used last comes first -----------------------------------

/** The next tab in the order of use. The order itself changes only once Ctrl is let go. */
export function walkOn(direction: 1 | -1): Tab | undefined {
  walk ??= { tabs: [...new Set([...state.recent, ...state.tabs])], at: 0 };
  walk.tabs = walk.tabs.filter((tab) => state.tabs.includes(tab));
  if (walk.tabs.length < 2) return undefined;
  walk.at = (walk.at + direction + walk.tabs.length) % walk.tabs.length;
  return walk.tabs[walk.at];
}

/** Ctrl was let go: the tab that is open now is the one used last. */
export function endWalk() {
  if (!walk) return;
  walk = undefined;
  const tab = state.tabs.find((open) => open.id === state.active);
  if (tab) remember(tab);
}
