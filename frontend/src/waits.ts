// What the window is waiting for. Nothing in the window stands still for an
// answer: a question goes out, the window goes on, and the answer is drawn when
// it comes. Every open question is kept here, so that it can be shown where it
// belongs and listed in the status line.
import { changed, type Place, samePlace, state } from "./store";

/** A quick answer shows no sign of waiting, so nothing flickers. */
const SHOW_AFTER = 400;

export interface Wait {
  id: number;
  /** In plain words, such as "Reading dbo.Orders". */
  what: string;
  since: number;
  /** True once it has lasted longer than a moment. */
  shown: boolean;
  place?: Place;
}

let waitsSoFar = 0;

/** Runs a call to the program and shows the wait for it, if it lasts. */
export async function waitFor<T>(what: string, place: Place | undefined, call: Promise<T>): Promise<T> {
  const wait: Wait = { id: ++waitsSoFar, what, since: Date.now(), shown: false, place };
  state.waits.push(wait);
  const show = window.setTimeout(() => {
    wait.shown = true;
    changed();
  }, SHOW_AFTER);
  try {
    return await call;
  } finally {
    window.clearTimeout(show);
    state.waits = state.waits.filter((open) => open !== wait);
    changed();
  }
}

/** The wait for exactly this connection, database or object, once it lasts long enough to be seen. */
export function shownWait(place: Place): Wait | undefined {
  return state.waits.find((wait) => wait.shown && !!wait.place && samePlace(wait.place, place));
}
