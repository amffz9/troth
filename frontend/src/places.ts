// Where something is, in words, always in the same order: the connection, the
// database, the object.
import { conn, dbView, type Place } from "./store";

/** "billing-dev › Billing", or "billing-dev" for a whole connection. */
export function placeName(place: Place): string {
  const label = conn(place.profile)?.profile.label ?? "a deleted connection";
  const database = place.db === undefined ? undefined : dbView(place.profile, place.db);
  return database ? `${label} › ${database.name}` : label;
}
