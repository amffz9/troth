// Actions on whole databases: their page, accepting one that became another
// (design §3.3), and setting an environment.
import { invoke } from "./bridge";
import { refetchConnections, refetchNames, refetchWarnings } from "./heldViews";
import { dbKey } from "./ids";
import { sayError } from "./messages";
import type { Step } from "./nextstep";
import { activate, openTab } from "./opentabs";
import { placeName } from "./places";
import { state } from "./store";
import { dateTime } from "./text";
import type { ConnectionView, DatabaseView, Environment } from "./types";
import { waitFor } from "./waits";

/** Opens the page of a database. For one that is not the one seen before, it compares the two. */
export function openOverview(profileId: string, db: string) {
  const id = "overview:" + dbKey(profileId, db);
  if (state.tabs.some((tab) => tab.id === id)) activate(id);
  else openTab({ id, kind: "overview", profile: profileId, db });
  void refetchNames(profileId, db); // what the program holds of it; this reads no database
}

/** Opens the page "What to look at". */
export function openAttention() {
  const id = "attention";
  if (state.tabs.some((tab) => tab.id === id)) activate(id);
  else openTab({ id, kind: "attention" });
}

/**
 * Accepts databases as they are on screen: the token belongs to the evidence
 * that was shown, so the core refuses if another one answers by now.
 */
export async function acceptAll({ profile }: ConnectionView, shown: DatabaseView[]) {
  const place = { profile: profile.id };
  const reply = await waitFor(
    `Accepting ${shown.map((database) => database.name).join(", ")} on ${placeName(place)}`,
    place,
    invoke<ConnectionView>("acceptDatabases", {
      profile: profile.id,
      items: shown.map((database) => ({ id: database.id, token: database.difference!.token })),
    }),
  );
  if (reply.error) sayError(reply.error, `accept:${profile.id}`);
  await Promise.all([refetchConnections(), refetchWarnings()]);
}

export const acceptStep = (connection: ConnectionView, database: DatabaseView): Step => ({
  label: `Accept the one created ${dateTime(database.difference!.now.createDate)}`,
  run: () => void acceptAll(connection, [database]),
});

/** Sets a database's own environment; an empty one makes it follow its connection again. */
export async function setEnvironment(profileId: string, db: string, env: Environment) {
  const reply = await invoke("setEnvironment", { profile: profileId, database: db, environment: env });
  if (reply.error) sayError(reply.error);
  await Promise.all([refetchConnections(), refetchWarnings()]);
}
