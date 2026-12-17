// Constraints, and the triggers of a table or view, are objects of their own on
// the server: three or more for every table. They belong to their table, whose
// page shows them, so the explorer leaves them out. Search still finds them by
// name and opens their table. Database-level triggers are not parts of a table.
import type { DbObject, Edge, NamesView, ObjectKey, ObjectRow } from "./types";

/**
 * Whether an object is shown on its table's page and not on its own. One that
 * does not say which table it belongs to stays in the explorer, because
 * leaving it out would hide it.
 */
export function isTablePart(key: ObjectKey): boolean {
  return (key.class === "constraint" || key.class === "trigger") && !!key.parent;
}

/** Whether opening this object must open its table instead. */
export function opensItsTable(key: ObjectKey): boolean {
  return key.class === "constraint" || key.class === "trigger";
}

/** The objects of a name list the explorer shows, whatever their state. */
export function objectsToList(names: NamesView | undefined) {
  return (names?.objects ?? []).filter((row) => !isTablePart(row.object.key));
}

/** False for an object that was dropped or is gone from the list. Its id can be another object's now. */
function isListedNow(row: ObjectRow): boolean {
  return row.state !== "dropped" && row.state !== "no-longer-listed";
}

/**
 * The table or view a part belongs to: by the part's own parent, or for a
 * foreign key by a loaded edge with the same key. Undefined when neither says.
 */
export function tableOf(part: ObjectKey, names: NamesView | undefined, edges: Edge[]): DbObject | undefined {
  if (part.parent) {
    const listed = names?.objects?.find(
      (row) => row.object.key.id === part.parent && !opensItsTable(row.object.key) && isListedNow(row),
    );
    if (listed) return listed.object;
  }
  const from = edges.find(
    (edge) => edge.key.db === part.db && edge.key.id === part.id && edge.key.created === part.created,
  )?.from;
  if (from?.state !== "resolved") return undefined;
  return { key: from.key, schema: from.schema ?? "", name: from.name ?? "" };
}
