// Going to a place: its tab if one is open, and else its row in the explorer.
import { focusSoon } from "./focus";
import { connNode, dbNode } from "./ids";
import { activate } from "./opentabs";
import { reviewCertificate } from "./certificateActions";
import { editConnection } from "./connectionActions";
import { openOverview } from "./databaseActions";
import { openFound } from "./lookupActions";
import type { DbObject } from "./types";
import { changed, conn, type Place, samePlace, state, tabPlace } from "./store";

export function goToPlace(place: Place) {
  const tab = state.tabs.find((open) => samePlace(tabPlace(open), place));
  if (tab) activate(tab.id);
  else showInExplorer(place);
}

/** Opens the page of a connection, a database or an object. */
export function openPageOf(place: Place, object?: DbObject) {
  if (object) void openFound(place.profile, object);
  else if (place.db !== undefined) openOverview(place.profile, place.db);
  else if (conn(place.profile)?.certificateChange) reviewCertificate(place.profile);
  else editConnection(place.profile);
}

/** Opens the way to a connection, database or object in the explorer, and goes there. */
export function showInExplorer(place: Place) {
  state.expanded.add(connNode(place.profile));
  state.selected = place.db === undefined ? connNode(place.profile) : dbNode(place.profile, place.db);
  state.area = "tree";
  changed();
  focusSoon(() => document.getElementById("tree"));
}
