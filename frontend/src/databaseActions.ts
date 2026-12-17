// Actions on whole databases: accepting one that became another (design §3.3)
// and setting an environment.
import { invoke } from "./bridge";
import type { ConnectionView, DatabaseView, Environment } from "./types";
import { changed, type ChangedDatabasesTab, state } from "./store";
import { sayError } from "./messages";
import { activate, openTab } from "./opentabs";
import { placeName } from "./places";
import { waitFor } from "./waits";
import { refetchConnections, refetchWarnings } from "./heldViews";

/** Opens the page that shows which databases of a connection are not the ones seen before. */
export function openChangedDatabases(profileId: string) {
  const id = "changed:" + profileId;
  if (state.tabs.some((tab) => tab.id === id)) activate(id);
  else openTab({ id, kind: "changed", profile: profileId, busy: false });
}

/**
 * Accepts databases as they are on screen: the token belongs to the evidence
 * that was shown, so the core refuses if another one answers by now.
 */
export async function acceptDatabases(tab: ChangedDatabasesTab, shown: DatabaseView[]) {
  tab.busy = true;
  tab.error = undefined;
  changed();
  const place = { profile: tab.profile };
  const reply = await waitFor(
    `Accepting ${shown.map((database) => database.name).join(", ")} on ${placeName(place)}`,
    place,
    invoke<ConnectionView>("acceptDatabases", {
      profile: tab.profile,
      items: shown.map((database) => ({ id: database.id, token: database.difference!.token })),
    }),
  );
  tab.busy = false;
  tab.error = reply.error;
  changed();
  await Promise.all([refetchConnections(), refetchWarnings()]);
}

/** Sets a database's own environment; an empty one makes it follow its connection again. */
export async function setEnvironment(profileId: string, db: string, env: Environment) {
  const reply = await invoke("setEnvironment", { profile: profileId, database: db, environment: env });
  if (reply.error) sayError(reply.error);
  await Promise.all([refetchConnections(), refetchWarnings()]);
}
