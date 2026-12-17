// What the explorer shows now: its rows, which one is selected, and which one
// stands for the open tab.
import { activeTab, changed, changesSoFar, state, tabPlace } from "./store";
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
