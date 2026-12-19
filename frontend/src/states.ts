// What is not as it should be, in one word and in the core's own sentences. A
// connection, database or object that is in order has no state here: nothing is
// said about it. Every reason the core gives is part of "why" and is shown in
// full; the words are only its short form.
import { state } from "./store";
import type {
  ConnectionView,
  DatabaseView,
  EndState,
  Mark,
  MarkKind,
  ObjectView,
  Transport,
  UnitState,
} from "./types";
import { connectionsUnconfirmed, namesId } from "./heldViews";
import { hhmm } from "./text";
import { retryText, type Tone, unconfirmedReason } from "./words";

export interface ItemState {
  word: string;
  tone: Tone;
  why: string;
  /** What is shown of it is from an earlier time, or only its name is known. */
  old?: boolean;
}

/** Sentences that are there, each once, as one text. */
const sentences = (...parts: Array<string | null | undefined | false>) =>
  [
    ...new Set(
      parts
        .filter((part): part is string => !!part)
        .flatMap((part) => part.trim().split(/(?<=[.!?])\s+(?=[A-Z])/)),
    ),
  ].join(" ");

const unconfirmed: ItemState = { word: "unconfirmed", tone: "warn", why: unconfirmedReason, old: true };

// ---- connections -------------------------------------------------------------

const transportState: Record<Exclude<Transport, "connected">, Omit<ItemState, "why">> = {
  connecting: { word: "connecting…", tone: "info" },
  disconnected: { word: "not connected", tone: "quiet", old: true },
  "engine-silent": { word: "no engine answers", tone: "bad", old: true },
  "login-refused": { word: "login refused", tone: "bad", old: true },
  "certificate-refused": { word: "certificate refused", tone: "bad", old: true },
  unreachable: { word: "unreachable", tone: "bad", old: true },
};

export function connectionState(connection: ConnectionView): ItemState | undefined {
  const { transport, message } = connection;
  const since = connection.since ? `Since ${hhmm(connection.since)}.` : "";
  if (connection.certificateChange)
    return { word: "certificate changed", tone: "warn", why: sentences(message, since), old: true };
  if (transport === "connected") {
    if (connectionsUnconfirmed()) return unconfirmed;
    return message ? { word: "not complete", tone: "warn", why: message } : undefined;
  }
  const password = connection.needsPassword && "A password is needed.";
  return { ...transportState[transport], why: sentences(message, password, since) };
}

// ---- databases ---------------------------------------------------------------

/** What is known of a database comes from the connection list and from its names. Either can be behind. */
const databaseUnconfirmed = (profileId: string, db: string) =>
  connectionsUnconfirmed() || state.outdated.has(namesId(profileId, db));

/** Every reason the core gives about a database now. */
const databaseReasons = (database: DatabaseView) =>
  sentences(
    retryText(database.names.attempt),
    !database.show.allow && database.show.reason,
    database.names.error,
    ...(database.names.mark.reasons ?? []),
    database.read.reason,
    database.show.reason,
  );

/** The state of a database as dbView in store.ts gives it. */
export function databaseState(connection: ConnectionView, database: DatabaseView): ItemState | undefined {
  const why = databaseReasons(database);
  if (database.identity === "changed") return { word: "different database", tone: "bad", why, old: true };
  if (database.identity === "not-listed") return { word: "not listed now", tone: "warn", why, old: true };
  const notRead = database.names.state === "not-loaded";
  if (database.opening && (database.identity === "unknown" || database.availability === "unknown" || notRead))
    return { word: "checking", tone: "info", why: "It waits for its turn, or is being read now." };
  if (database.identity === "unknown") return { word: "not known yet", tone: "quiet", why, old: true };
  if (connection.transport === "connected") {
    if (database.availability === "not-ready")
      return { word: database.engineState.toLowerCase() || "not ready", tone: "bad", why, old: true };
    if (database.availability === "blocked") return { word: "blocked", tone: "bad", why, old: true };
    if (database.availability === "unknown") return { word: "not checked", tone: "warn", why, old: true };
  }
  if (notRead) return { word: "not read", tone: "quiet", why, old: true };
  return unitState(database.names, databaseUnconfirmed(connection.profile.id, database.id), why);
}

// ---- objects, names and sources ------------------------------------------------

/** A unit of what was read, or an object row, which has the same marks. */
export interface Unitlike {
  state: UnitState;
  mark?: Mark;
  error?: string;
  attempt?: number;
}

const unitStates: Record<Exclude<UnitState, "read" | "not-loaded">, Omit<ItemState, "why">> = {
  loading: { word: "reading…", tone: "info" },
  stale: { word: "stale", tone: "warn", old: true },
  failed: { word: "read failed", tone: "bad", old: true },
  "no-longer-listed": { word: "no longer listed", tone: "warn", old: true },
  dropped: { word: "dropped", tone: "warn", old: true },
};

const markStates: Record<Exclude<MarkKind, "" | "read">, Omit<ItemState, "why">> = {
  stale: { word: "stale", tone: "warn", old: true },
  partial: { word: "partial", tone: "warn" },
  inconsistent: { word: "inconsistent", tone: "bad" },
};

/**
 * The state of something that was read. isUnconfirmedNow must say whether
 * the window cannot confirm it (isUnconfirmed in store.ts): what cannot be confirmed never
 * passes as current.
 */
export function unitState(
  unit: Unitlike,
  isUnconfirmedNow: boolean,
  why = sentences(retryText(unit.attempt), unit.error, ...(unit.mark?.reasons ?? [])),
): ItemState | undefined {
  if (unit.state === "not-loaded") return undefined; // only its name is shown, and that is current
  if (unit.state !== "read") return { ...unitStates[unit.state], why };
  const kind = unit.mark?.kind;
  if (kind && kind !== "read") {
    const marked = { ...markStates[kind], why };
    // Partial says what was visible, not how old it is. Both must be told.
    return isUnconfirmedNow
      ? { ...marked, word: `${marked.word}, unconfirmed`, why: sentences(why, unconfirmedReason), old: true }
      : marked;
  }
  return isUnconfirmedNow ? { ...unconfirmed, why: sentences(unconfirmedReason, why) } : undefined;
}

const earlier: ItemState = {
  word: "earlier",
  tone: "warn",
  why: "Read from the database seen before. Not current.",
  old: true,
};

/** The state of an open object: what its database allows counts before its own marks. */
export function openObjectState(
  view: ObjectView | undefined,
  database: DatabaseView | undefined,
  isUnconfirmedNow: boolean,
): ItemState | undefined {
  if (view?.history) return { ...earlier, why: sentences(earlier.why, database?.show.reason) };
  if (database && !database.show.allow)
    return {
      word: "not shown",
      tone: "bad",
      why: database.show.reason || "The data of this database may not be shown now.",
      old: true,
    };
  return view && unitState(view.unit, isUnconfirmedNow);
}

/** Whether somebody should look at it. Work in progress and what was not read yet are no trouble. */
export const isTrouble = (item: ItemState | undefined) =>
  !!item && item.tone !== "info" && item.tone !== "quiet";

/** An end of a foreign key that does not lead to a table the window can open. */
export const endWords: Record<Exclude<EndState, "resolved">, string> = {
  "not-accessible": "a table this login cannot see",
  "outside-scope": "in another database, not loaded",
  missing: "target does not exist",
  unknown: "cannot be resolved",
};
