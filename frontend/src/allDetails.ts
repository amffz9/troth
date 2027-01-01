// "Read all details": every object of a database is read, so that all of it is
// held without opening each one. The program does the reading. How far it is
// comes with the database (DatabaseView.detailsLoad) and stands in the status line.
import { invoke } from "./bridge";
import { dbKey } from "./ids";
import { say, sayError, takeBack } from "./messages";
import { focusPageSoon } from "./opentabs";
import { placeName } from "./places";
import type { DetailsLoaded } from "./types";

/** Names the subject, so that what is said of one reading takes the place of what was said before. */
const subject = (profileId: string, db: string) => `details:${dbKey(profileId, db)}`;

export async function readAllDetails(profileId: string, db: string) {
  const about = subject(profileId, db);
  const name = placeName({ profile: profileId, db }); // before it can be gone
  takeBack(about); // what the last reading came to
  const reply = await invoke<DetailsLoaded>("loadDetails", { profile: profileId, database: db });
  if (reply.error || !reply.value) return sayError(reply.error ?? "Nothing came back.", about);
  const loaded = reply.value;
  const isComplete = !loaded.failed && !loaded.reason;
  say(outcome(name, loaded), { about, tone: isComplete ? "ok" : "warn", stay: !isComplete });
}

/** Ends the reading. What came of it is then said by readAllDetails, which waits for it. */
export async function stopReadingDetails(profileId: string, db: string) {
  const reply = await invoke<null>("stopLoadingDetails", { profile: profileId, database: db });
  if (reply.error) sayError(reply.error, subject(profileId, db));
  focusPageSoon(); // the button that had the focus is gone
}

/** Such as "Details of Billing: 12 read, 40 already held, 2 could not be read." */
function outcome(name: string, loaded: DetailsLoaded): string {
  const { listed, read, alreadyHeld, failed, stopped, reason } = loaded;
  const left = listed - read - alreadyHeld - failed;
  const counts = [`${read} read`, `${alreadyHeld} already held`];
  if (failed) counts.push(`${failed} could not be read`);
  if (left > 0) counts.push(`${left} not reached`);
  const sentence = `Details of ${name}: ${counts.join(", ")}.`;
  if (reason) return `${sentence} ${reason}`;
  return stopped ? `Stopped. ${sentence}` : sentence;
}
