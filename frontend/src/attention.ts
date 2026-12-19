// Everything that somebody should look at, in the order it deserves it: first
// what waits for a decision, then what cannot be read, then what is not current.
import { acceptStep } from "./databaseActions";
import { connectionStep, databaseStep, type Step } from "./nextstep";
import { connectionState, databaseState, isTrouble, type ItemState } from "./states";
import { changesSoFar, heldNames, type Place, refusingOne, state } from "./store";
import { objectsToList } from "./tableParts";
import { objectRowState } from "./treerows";
import { dateTime } from "./text";
import type { ConnectionView, DatabaseDifference, DatabaseView, ObjectRow } from "./types";

export interface Concern {
  place: Place;
  connection: ConnectionView;
  database?: DatabaseView;
  object?: ObjectRow;
  state: ItemState;
  steps: Step[];
}

export interface Attention {
  decide: Concern[];
  broken: Concern[];
  notCurrent: Concern[];
}

let found: Attention = { decide: [], broken: [], notCurrent: [] };
let foundAt = -1;

/** Computed once for every change, however many parts of the window ask. */
export function attention(): Attention {
  if (foundAt !== changesSoFar()) {
    found = { decide: [], broken: [], notCurrent: [] };
    state.conns.forEach(lookAtConnection);
    foundAt = changesSoFar();
  }
  return found;
}

export function attentionCount(): number {
  const { decide, broken, notCurrent } = attention();
  return decide.length + broken.length + notCurrent.length + state.warnings.length;
}

const oneStep = (step: Step | undefined) => (step ? [step] : []);

function lookAtConnection(connection: ConnectionView) {
  const itemState = connectionState(connection);
  const isConnected = connection.transport === "connected";
  if (itemState && isTrouble(itemState)) {
    const list = connection.certificateChange ? "decide" : isConnected ? "notCurrent" : "broken";
    found[list].push({
      place: { profile: connection.profile.id },
      connection,
      state: itemState,
      steps: oneStep(connectionStep(connection)),
    });
  }
  // Without a connection nothing is wrong with its databases. They are only from before.
  if (isConnected) for (const listed of connection.databases ?? []) lookAtDatabase(connection, listed);
}

function lookAtDatabase(connection: ConnectionView, listed: DatabaseView) {
  const profile = connection.profile.id;
  const names = heldNames(profile, listed.id);
  const database = refusingOne(listed, names?.database);
  const itemState = databaseState(connection, database);
  if (itemState && isTrouble(itemState)) {
    const cannotBeRead = database.identity !== "matching" || database.availability !== "online";
    const list = database.difference ? "decide" : cannotBeRead ? "broken" : "notCurrent";
    found[list].push({
      place: { profile, db: database.id },
      connection,
      database,
      state: database.difference ? withDates(itemState, database.difference) : itemState,
      steps: database.difference
        ? state.contactLost !== undefined || database.opening
          ? []
          : [acceptStep(connection, database), ...oneStep(databaseStep(connection, database))]
        : oneStep(databaseStep(connection, database)),
    });
  }
  if (!itemState?.old) lookAtObjects(connection, database);
}

const withDates = (itemState: ItemState, { before, now }: DatabaseDifference): ItemState => ({
  ...itemState,
  why: `${itemState.why} The one before was created ${dateTime(before.createDate)}, this one ${dateTime(now.createDate)}.`,
});

/** Only of databases whose names the window holds. The page says so. */
function lookAtObjects(connection: ConnectionView, database: DatabaseView) {
  const profile = connection.profile.id;
  const names = heldNames(profile, database.id);
  for (const object of objectsToList(names)) {
    const itemState = objectRowState({ connection, database, object });
    if (!itemState || !isTrouble(itemState)) continue;
    const { key } = object.object;
    found.notCurrent.push({
      place: { profile, db: database.id, key },
      connection,
      database,
      object,
      state: itemState,
      steps: [], // its page has them
    });
  }
}
