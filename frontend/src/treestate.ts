// What the explorer shows now: its rows, which one is selected, and which one
// stands for the open tab.
import { refetchNames } from "./heldViews";
import { activeTab, changed, changesSoFar, state, type Tab, tabPlace } from "./store";
import { connNode, dbKey, dbNode, kindNode, objNode, schemaNode } from "./ids";
import type { Place } from "./store";
import { flatten, type Row } from "./treerows";

let rows: Row[] = [];
let rowsOf = -1;

/** The explorer's rows. Computed once for every change, however many parts of the window ask. */
export function currentRows(): Row[] {
  if (rowsOf !== changesSoFar()) {
    rows = flatten(state);
    rowsOf = changesSoFar();
  }
  return rows;
}

/** Whether the names of a database are being read now, at the user's request. */
export const isReadingNames = (profileId: string, db: string) => state.namesBusy.has(dbKey(profileId, db));

export function select(node: string) {
  state.selected = node;
  state.area = "tree";
  changed();
}

/** Opens the way to what a tab shows and selects its row, so that no row of another place stays selected. */
export function followInTree(tab: Tab) {
  const place = tabPlace(tab);
  if (place) selectPlace(place);
}

/** Selects the row of a connection, database or object, and opens every row above it. */
export function selectPlace(place: Place) {
  const path = pathTo(place);
  for (const node of path.slice(0, -1)) state.expanded.add(node);
  state.selected = path.at(-1)!;
  changed();
  // The rows of an object come from the names the program holds. This reads no database.
  if (place.key && !state.names.has(dbKey(place.profile, place.key.db)))
    void refetchNames(place.profile, place.key.db);
}

/** The rows from the connection down to a place, whether they are drawn or not. */
export function pathTo(place: Place): string[] {
  const path = [connNode(place.profile)];
  if (place.db === undefined) return path;
  path.push(dbNode(place.profile, place.db));
  if (!place.key) return path;
  const schema = schemaOf(place);
  if (schema !== undefined) {
    if (schema !== "") path.push(schemaNode(place.profile, place.db, schema));
    path.push(kindNode(place.profile, place.db, schema, place.key.class));
  }
  path.push(objNode(place.profile, place.key));
  return path;
}

/** The schema of an object, from its names list or its open tab. Undefined while neither is there. */
function schemaOf(place: Place): string | undefined {
  for (const tab of state.tabs) {
    if (tab.kind !== "object" || tab.profile !== place.profile || !place.key) continue;
    if (objNode(tab.profile, tab.key) === objNode(place.profile, place.key)) return tab.schema;
  }
  return undefined;
}

/**
 * The row that carries the sign "open": the open thing's own, or the closed
 * row that it is in.
 */
export function openRow(shown: Row[]): { index: number; isInside: boolean } | undefined {
  const tab = activeTab();
  const place = tab && tabPlace(tab);
  if (!place) return undefined;
  const path = pathTo(place);
  const places = new Map(path.map((node, depth) => [node, depth]));
  let deepest: { index: number; depth: number } | undefined;
  shown.forEach((row, index) => {
    const depth = places.get(row.node);
    if (depth !== undefined && depth > (deepest?.depth ?? -1)) deepest = { index, depth };
  });
  return deepest && { index: deepest.index, isInside: deepest.depth < path.length - 1 };
}
