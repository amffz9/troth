// Going to a place: its tab if one is open, and else its row in the explorer.
import { explorerSelection } from "./treerows";
import { say } from "./messages";
import { focusSoon } from "./focus";
import { activate } from "./opentabs";
import { reviewCertificate } from "./certificateActions";
import { editConnection } from "./connectionActions";
import { openOverview } from "./databaseActions";
import { openFound } from "./lookupActions";
import { selectPlace } from "./treestate";
import type { DbObject } from "./types";
import { changed, conn, type Place, samePlace, state, tabPlace } from "./store";

export function goToPlace(place: Place) {
  const tab = state.tabs.find((open) => open.kind !== "query" && samePlace(tabPlace(open), place));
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
  const connection = conn(place.profile);
  const db = connection?.databases?.find((d) => d.id === place.db);
  const selected = connection && explorerSelection(connection);
  if (db && selected && !selected.has(db.name)) {
    selectPlace({ profile: place.profile });
    say("This database is hidden in Explorer.", {
      action: { label: "Choose databases…", run: () => editConnection(place.profile, "databases") },
    });
  } else selectPlace(place);
  state.area = "tree";
  changed();
  focusSoon(() => document.getElementById("tree"));
}
