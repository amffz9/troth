// Verify, details and search: views opened on request.
import { invoke, invokeHeld } from "./bridge";
import type { DbObject, SearchView, VerifyView } from "./types";
import { connNode, dbKey, dbNode, keyId } from "./ids";
import { changed, currentTarget, heldNames, state, type VerifyTab, viewOf } from "./store";
import { refetchNames, showDetailsOf } from "./heldViews";
import { say } from "./messages";
import { activate, openTab } from "./opentabs";
import { placeName } from "./places";
import { waitFor } from "./waits";
import { openObject, type OpenOptions } from "./objectActions";
import { opensItsTable, tableOf } from "./tableParts";
import { qualifiedName } from "./text";

export async function openVerify(profileId: string, db: string) {
  const id = "verify:" + dbKey(profileId, db);
  let tab = state.tabs.find((x) => x.id === id) as VerifyTab | undefined;
  if (tab) activate(id);
  else {
    tab = { id, kind: "verify", profile: profileId, db, run: 0, busy: true };
    openTab(tab);
  }
  const run = ++tab.run;
  tab.busy = true;
  tab.error = undefined;
  changed();
  const place = { profile: profileId, db };
  const reply = await waitFor(
    `Verifying ${placeName(place)}`,
    place,
    invoke<VerifyView>("verify", { profile: profileId, database: db }),
  );
  if (run !== tab.run) return;
  tab.busy = false;
  tab.error = reply.error;
  if (reply.value) tab.view = reply.value;
  changed();
}

/** Opens the details panel for the open tab. */
export function openDetailsOfTab() {
  state.area = "content";
  openDetails();
}

/** Opens the details panel for whatever the user is looking at. */
export function openDetails() {
  state.detailsOpen = true;
  showDetailsOf(currentTarget());
}

/**
 * Opens the details of a connection or database that is not the current one.
 * The panel always follows the current target, so this selects it first.
 */
export function openDetailsOf(profileId: string, db?: string) {
  state.expanded.add(connNode(profileId));
  state.selected = db === undefined ? connNode(profileId) : dbNode(profileId, db);
  state.area = "tree";
  openDetails();
}

/** Opens an object found by name. A constraint or trigger opens its table, which shows it. */
export async function openFound(profileId: string, found: DbObject, options?: OpenOptions) {
  const { key } = found;
  if (!opensItsTable(key)) return openObject(profileId, key, found.schema, found.name, options);
  await refetchNames(profileId, key.db); // the list that knows the table's name
  const names = heldNames(profileId, key.db);
  // Its table is known by a number, which the server gives to another table once the first is
  // gone. So the number counts only while the part itself is still there.
  if (names && !names.objects?.some((row) => keyId(row.object.key) === keyId(key)))
    return say(
      `${qualifiedName(found.schema, found.name)} is no longer there. It was dropped, renamed or made anew since it was found.`,
      { tone: "warn" },
    );
  const edges = state.tabs.flatMap((tab) =>
    tab.kind === "object" && tab.profile === profileId
      ? [...(viewOf(tab)?.foreignKeys ?? []), ...(viewOf(tab)?.referencedBy ?? [])]
      : [],
  );
  const table = tableOf(key, names, edges);
  if (table) return openObject(profileId, table.key, table.schema, table.name, options);
  say(
    `${qualifiedName(found.schema, found.name)} is a ${key.class} and is shown on its table's page, but which table that is could not be determined.`,
    { tone: "warn" },
  );
}

/** How many names one search returns; the palette says so when there are more. */
const SEARCH_LIMIT = 200;

export async function search(query: string): Promise<{ view?: SearchView; error?: string }> {
  const reply = await invokeHeld<SearchView>("search", { query, limit: SEARCH_LIMIT });
  return { view: reply.value, error: reply.error };
}
