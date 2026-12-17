// Explorer actions: expanding a database and loading its names.
import { invoke } from "./bridge";
import type { NamesView } from "./types";
import { changed, conn, dbKey, dbNode, notify, schemaNode, state } from "./store";
import { refetchNames } from "./heldViews";
import { objectsToList } from "./tableParts";

/** Shows the names held for a database, and reads them if there are none yet. */
export async function expandDb(profileId: string, db: string) {
  state.expanded.add(dbNode(profileId, db));
  changed();
  await refetchNames(profileId, db);
  const names = state.names.get(dbKey(profileId, db));
  if (!names) return; // the explorer says why, or the connection is gone
  expandFirstSchemas(profileId, db, names);
  if (names.database.names.state === "not-loaded" && names.database.read.allow)
    await loadNames(profileId, db);
}

/** Reads the names from the database again. */
export async function loadNames(profileId: string, db: string) {
  const key = dbKey(profileId, db);
  state.namesBusy.add(key);
  state.expanded.add(dbNode(profileId, db));
  changed();
  const reply = await invoke<NamesView>("loadNames", { profile: profileId, database: db });
  state.namesBusy.delete(key);
  changed();
  if (!conn(profileId)) return; // deleted meanwhile
  if (reply.error) notify(reply.error);
  await refetchNames(profileId, db);
  const names = state.names.get(key);
  if (names) expandFirstSchemas(profileId, db, names);
}

/** Reads the objects that are missing or out of date, in the background. */
export async function introspect(profileId: string, db: string) {
  const reply = await invoke<null>("introspect", { profile: profileId, database: db });
  if (reply.error) notify(reply.error);
}

/** Ends the background reading after the batch being read now. */
export async function stopIntrospection(profileId: string, db: string) {
  const reply = await invoke<null>("stopIntrospection", { profile: profileId, database: db });
  if (reply.error) notify(reply.error);
}

/** Opens the schemas most people want to see: dbo, or all when there are few. */
function expandFirstSchemas(profileId: string, db: string, names: NamesView) {
  const schemas = new Set(objectsToList(names).map((row) => row.object.schema));
  for (const schema of schemas) {
    if (schemas.size <= 2 || schema === "dbo") state.expanded.add(schemaNode(profileId, db, schema));
  }
  changed();
}

export function toggle(node: string) {
  const parts = JSON.parse(node) as string[];
  if (state.expanded.has(node)) {
    state.expanded.delete(node);
    changed();
    return;
  }
  if (parts[0] === "d") {
    void expandDb(parts[1], parts[2]);
    return;
  }
  state.expanded.add(node);
  changed();
}
