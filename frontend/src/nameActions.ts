// Explorer actions: expanding a database and loading its names.
import { invoke } from "./bridge";
import type { NamesView } from "./types";
import { dbKey, dbNode, nodeParts } from "./ids";
import { changed, conn, state } from "./store";
import { sayError } from "./messages";
import { placeName } from "./places";
import { waitFor } from "./waits";
import { refetchNames } from "./heldViews";

/** Shows the names held for a database, and reads them if there are none yet. */
export async function expandDb(profileId: string, db: string) {
  state.expanded.add(dbNode(profileId, db));
  changed();
  await refetchNames(profileId, db);
  const names = state.names.get(dbKey(profileId, db));
  if (!names) return; // the explorer says why, or the connection is gone
  if (names.database.names.state === "not-loaded" && names.database.read.allow)
    await loadNames(profileId, db);
}

/** Reads the names from the database again. */
export async function loadNames(profileId: string, db: string) {
  const key = dbKey(profileId, db);
  state.namesBusy.add(key);
  state.expanded.add(dbNode(profileId, db));
  changed();
  const place = { profile: profileId, db };
  const reply = await waitFor(
    `Reading the names of ${placeName(place)}`,
    place,
    invoke<NamesView>("loadNames", { profile: profileId, database: db }),
  );
  state.namesBusy.delete(key);
  changed();
  if (!conn(profileId)) return; // deleted meanwhile
  if (reply.error) sayError(reply.error, `names:${key}`);
  await refetchNames(profileId, db);
}

/** Opens or closes a row of the explorer. */
export function toggle(node: string) {
  if (state.expanded.has(node)) {
    state.expanded.delete(node);
    changed();
    return;
  }
  const { what, profile, db } = nodeParts(node);
  if (what === "database" && db !== undefined) {
    void expandDb(profile, db);
    return;
  }
  state.expanded.add(node);
  changed();
}
