// Going to a place: its tab if one is open, and else its row in the explorer.
import { focusSoon } from "./focus";
import { connNode, dbNode } from "./ids";
import { activate } from "./opentabs";
import { changed, type Place, samePlace, state, tabPlace } from "./store";

export function goToPlace(place: Place) {
  const tab = state.tabs.find((open) => samePlace(tabPlace(open), place));
  if (tab) activate(tab.id);
  else showInExplorer(place);
}

/** Opens the way to a connection, database or object in the explorer, and goes there. */
export function showInExplorer(place: Place) {
  state.expanded.add(connNode(place.profile));
  state.selected = place.db === undefined ? connNode(place.profile) : dbNode(place.profile, place.db);
  state.area = "tree";
  changed();
  focusSoon(() => document.getElementById("tree"));
}
