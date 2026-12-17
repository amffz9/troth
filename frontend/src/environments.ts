// The environment of a connection, and the one a database can have of its own.
// On live, and while none is set, Troth reads again only when the user asks, so
// taking that away is asked about first, and can be taken back.
import { invoke } from "./bridge";
import type { Option } from "./formfields";
import { refetchConnections, refetchWarnings } from "./heldViews";
import { say, sayError } from "./messages";
import { placeName } from "./places";
import { ask } from "./questions";
import { conn, dbView, type Place } from "./store";
import type { ConnectionView, Environment } from "./types";
import { environmentWord } from "./words";

export const environments: Array<Option<Environment>> = [
  { value: "dev", label: "dev" },
  { value: "staging", label: "staging" },
  { value: "live", label: "live" },
  { value: "", label: "not set: treated as live" },
];

const isGuarded = (environment: Environment) => environment === "live" || environment === "";

/** Whether the change takes the care away that a live server gets. */
const loosens = (before: Environment, after: Environment) => isGuarded(before) && !isGuarded(after);

/** Asks before an environment is loosened. Any other change runs at once. */
export function askBeforeLoosening(
  change: { name: string; before: Environment; after: Environment; stillOpen: () => boolean },
  run: () => void,
) {
  const { name, before, after, stillOpen } = change;
  if (!loosens(before, after)) return run();
  const now = before ? "It is live now" : "No environment is set, so Troth treats it as live";
  ask({
    title: `${name} will no longer be treated as live`,
    text: `${now}: nothing on it is read again unless you ask. As ${after}, what is open is read again whenever you come back to this window, and queries can change data.`,
    safe: before ? "Keep it live" : "Keep it as it is",
    answer: { label: `Make it ${after}`, run },
    stillOpen,
  });
}

/** Sets the environment of a connection, or of one database; "" makes a database follow its connection. */
export function chooseEnvironment(place: Place, chosen: Environment) {
  const connection = conn(place.profile);
  const database = place.db === undefined ? undefined : dbView(place.profile, place.db);
  if (!connection || (place.db !== undefined && !database)) return;
  const ofConnection = connection.profile.environment ?? "";
  const own = database ? database.ownEnvironment : ofConnection;
  if (chosen === own) return;
  const before = database ? database.environment : ofConnection;
  const after = database ? chosen || ofConnection : chosen;
  const isThere = () => !!(place.db === undefined ? conn(place.profile) : dbView(place.profile, place.db));

  askBeforeLoosening({ name: placeName(place), before, after, stillOpen: isThere }, () => {
    void put(place, chosen).then((isDone) => {
      if (!isDone) return;
      say(`${placeName(place)} is ${environmentWord(after)} now.`, {
        tone: loosens(before, after) ? "warn" : "quiet",
        about: `environment:${place.profile}:${place.db ?? ""}`,
        stay: loosens(before, after),
        action: { label: "Undo", run: () => void put(place, own) },
      });
    });
  });
}

/** Returns whether it worked. What went wrong is said. */
async function put({ profile, db }: Place, environment: Environment): Promise<boolean> {
  const settings = conn(profile)?.profile;
  if (!settings) return false;
  const reply =
    db !== undefined
      ? await invoke("setEnvironment", { profile, database: db, environment })
      : await invoke<ConnectionView>("saveConnection", {
          // Without a password the stored one stays as it is.
          input: { profile: { ...settings, environment }, password: "", savePassword: false },
        });
  if (reply.error) sayError(reply.error);
  await Promise.all([refetchConnections(), refetchWarnings()]);
  return !reply.error;
}
