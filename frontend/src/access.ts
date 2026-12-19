// Whether queries may change data: a setting of a connection, which a database
// can have an exception to. Allowing changes asks first. Tags and automatic
// catalog refresh are separate settings and change nothing here.
import { invoke } from "./bridge";
import { refetchConnections, refetchWarnings } from "./heldViews";
import { say, sayError } from "./messages";
import { placeName } from "./places";
import { ask } from "./questions";
import { conn, dbView, type Place, state } from "./store";
import type { Access, ConnectionView } from "./types";
import { accessWord } from "./words";

/** Asks before queries may change data somewhere. Any other change runs at once. */
export function askBeforeAllowingChanges(
  change: { name: string; wasReadOnly: boolean; isReadOnly: boolean; stillOpen: () => boolean },
  run: () => void,
) {
  const { name, wasReadOnly, isReadOnly, stillOpen } = change;
  if (!wasReadOnly || isReadOnly) return run();
  ask({
    title: `Queries will be able to change data in ${name}`,
    text: "It is read-only now. Check the transaction mode before running a query. Some MySQL and MariaDB statements commit immediately.",
    safe: "Keep it read-only",
    answer: { label: "Allow changes", run },
    stillOpen,
  });
}

/** Sets a connection's access, or one database's exception; "" makes a database follow its connection. */
export function chooseAccess(place: Place, chosen: Access) {
  const connection = conn(place.profile);
  const database = place.db === undefined ? undefined : dbView(place.profile, place.db);
  if (!connection || (place.db !== undefined && !database)) return;
  const ofConnection: Access = connection.profile.allowChanges ? "writable" : "read-only";
  const own = database ? database.ownAccess : ofConnection;
  if (chosen === own || (!database && chosen === "")) return;
  const wasReadOnly = database ? database.readOnly : !connection.profile.allowChanges;
  const isReadOnly = (chosen || ofConnection) === "read-only";
  const isThere = () => !!(place.db === undefined ? conn(place.profile) : dbView(place.profile, place.db));

  askBeforeAllowingChanges({ name: placeName(place), wasReadOnly, isReadOnly, stillOpen: isThere }, () => {
    void put(place, chosen).then((isDone) => {
      if (!isDone || wasReadOnly === isReadOnly) return;
      say(`${placeName(place)}: ${accessWord(isReadOnly)} now.`, {
        tone: isReadOnly ? "quiet" : "warn",
        about: `access:${place.profile}:${place.db ?? ""}`,
        action: { label: "Undo", run: () => void put(place, own) },
      });
    });
  });
}

/** Sets the word shown beside one database; "" shows the connection's again. */
export async function setDatabaseTag(place: Required<Pick<Place, "profile" | "db">>, tag: string) {
  const database = dbView(place.profile, place.db);
  if (!database || database.ownTag === tag.trim()) return;
  const reply = await invoke("setDatabaseSettings", {
    profile: place.profile,
    database: place.db,
    settings: { access: database.ownAccess, tag: tag.trim() },
  });
  if (reply.error) sayError(reply.error);

  await refetchConnections();
}

/** Returns whether it worked. What went wrong is said. */
async function put({ profile, db }: Place, access: Access): Promise<boolean> {
  const settings = conn(profile)?.profile;
  if (!settings) return false;
  const reply =
    db !== undefined
      ? await invoke("setDatabaseSettings", {
          profile,
          database: db,
          settings: { access, tag: dbView(profile, db)?.ownTag ?? "" },
        })
      : await invoke<ConnectionView>("saveConnection", {
          // Without a password the stored one stays as it is.
          input: {
            profile: { ...settings, allowChanges: access === "writable" },
            password: "",
            savePassword: false,
          },
        });
  if (reply.error) sayError(reply.error);
  await Promise.all([refetchConnections(), refetchWarnings()]);
  if (!reply.error && db === undefined) {
    for (const tab of state.tabs)
      if (tab.kind === "connection" && tab.profile === profile)
        tab.draft.allowChanges = access === "writable";
  }
  return !reply.error;
}
