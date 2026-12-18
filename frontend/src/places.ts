// Where something is, in words, always in the same order: the connection, the
// database, the object.
import { conn, dbView, type Place } from "./store";
import type { ConnectionView } from "./types";

/** "billing-dev › Billing", or "billing-dev" for a whole connection. */
export function placeName(place: Place): string {
  const label = conn(place.profile)?.profile.label ?? "a deleted connection";
  const database = place.db === undefined ? undefined : dbView(place.profile, place.db);
  return database ? `${label} › ${database.name}` : label;
}

/** Where a connection leads: "127.0.0.1:1433", or the path of its file. */
export const routeOf = ({ profile, engine }: ConnectionView): string =>
  engine?.fileBased ? (profile.file ?? "") : `${profile.host}:${profile.port}`;
