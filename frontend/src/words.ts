// The display vocabulary: one word and one glyph for every state the core
// reports. Colour (the tone) is extra; the word is always shown.
import { state } from "./store";
import type {
  Availability,
  ConnectionView,
  EndState,
  Environment,
  IdentityState,
  Mark,
  MarkKind,
  Transport,
  UnitState,
} from "./types";
import { hhmm, hhmmss } from "./text";

export type Tone = "quiet" | "ok" | "info" | "warn" | "bad";
export interface Word {
  glyph: string;
  word: string;
  tone: Tone;
}

/** Shown in place of "read" and "CONNECTED" while the window cannot confirm them. */
const unconfirmedWord: Word = { glyph: "⚠", word: "UNCONFIRMED", tone: "warn" };

const transportWord: Record<Transport, Word> = {
  connected: { glyph: "●", word: "CONNECTED", tone: "ok" },
  connecting: { glyph: "◌", word: "CONNECTING", tone: "info" },
  disconnected: { glyph: "○", word: "DISCONNECTED", tone: "quiet" },
  "engine-silent": { glyph: "⚠", word: "NO ENGINE", tone: "bad" },
  "login-refused": { glyph: "✕", word: "LOGIN REFUSED", tone: "bad" },
  "certificate-refused": { glyph: "⚠", word: "CERTIFICATE REFUSED", tone: "bad" },
  unreachable: { glyph: "✕", word: "UNREACHABLE", tone: "bad" },
};

/**
 * The word for a connection. A changed certificate the user can settle has its
 * own. Callers must say whether the connection list is unconfirmed
 * (connectionsUnconfirmed in heldViews.ts): then nothing shows "CONNECTED".
 */
export function connectionWord(
  connection: Pick<ConnectionView, "transport" | "certificateChange">,
  unconfirmed: boolean,
): Word {
  if (connection.certificateChange) return { glyph: "⚠", word: "CERTIFICATE CHANGED", tone: "warn" };
  if (unconfirmed && connection.transport === "connected") return unconfirmedWord;
  return transportWord[connection.transport];
}

export const identityWord: Record<IdentityState, Word> = {
  matching: { glyph: "", word: "", tone: "quiet" },
  unknown: { glyph: "?", word: "NOT KNOWN YET", tone: "warn" },
  changed: { glyph: "⚠", word: "DIFFERENT DATABASE", tone: "bad" },
  "not-listed": { glyph: "?", word: "NOT LISTED", tone: "warn" },
};

export const availabilityWord: Record<Availability, Word> = {
  online: { glyph: "", word: "", tone: "quiet" },
  "not-ready": { glyph: "⚠", word: "NOT READY", tone: "bad" },
  blocked: { glyph: "⚠", word: "BLOCKED", tone: "bad" },
  unknown: { glyph: "?", word: "AVAILABILITY UNKNOWN", tone: "warn" },
};

/** A database that is being checked, or waits for its turn, after connecting. */
export const openingWord: Word = { glyph: "◌", word: "checking", tone: "info" };

export const unitWord: Record<UnitState, Word> = {
  "not-loaded": { glyph: "·", word: "not loaded", tone: "quiet" },
  loading: { glyph: "◌", word: "loading", tone: "info" },
  read: { glyph: "◷", word: "read", tone: "quiet" },
  stale: { glyph: "⚠", word: "STALE", tone: "warn" },
  failed: { glyph: "✕", word: "FAILED", tone: "bad" },
  "no-longer-listed": { glyph: "?", word: "NO LONGER LISTED", tone: "warn" },
  dropped: { glyph: "✕", word: "DROPPED", tone: "warn" },
};

export const markWord: Record<Exclude<MarkKind, "">, Word> = {
  read: { glyph: "◷", word: "read", tone: "quiet" },
  stale: { glyph: "⚠", word: "STALE", tone: "warn" },
  partial: { glyph: "⚠", word: "PARTIAL", tone: "warn" },
  inconsistent: { glyph: "✕", word: "INCONSISTENT", tone: "bad" },
};

export const unconfirmedReason = "This was read earlier. The window cannot confirm that it is still current.";

/**
 * The word for a unit, preferring its mark: "◷ read 14:02", "⚠ STALE". Callers
 * must say whether the view it comes from is unconfirmed (isUnconfirmed in
 * store.ts): an unconfirmed unit never shows "read".
 */
export function unitLabel(
  state: UnitState,
  mark: Mark | null | undefined,
  unconfirmed: boolean,
  seconds = false,
): Word {
  const markKind = mark?.kind;
  if (state === "read" && (!markKind || markKind === "read")) {
    if (unconfirmed) return unconfirmedWord;
    const time = mark?.at ? (seconds ? hhmmss(mark.at) : hhmm(mark.at)) : "";
    return { glyph: "◷", word: time ? `read ${time}` : "read", tone: "quiet" };
  }
  if (state === "read" && markKind) return markWord[markKind];
  if (
    state === "stale" ||
    state === "failed" ||
    state === "dropped" ||
    state === "no-longer-listed" ||
    state === "loading" ||
    state === "not-loaded"
  ) {
    return unitWord[state];
  }
  return markKind ? markWord[markKind] : unitWord[state];
}

/** The permanent badge of a connection whose certificate is not checked (design §3.1). */
export const unverifiedTLSWord: Word = { glyph: "⚠", word: "TLS UNVERIFIED", tone: "bad" };
export const unverifiedTLSReason =
  "The server's certificate is not verified: any certificate is accepted, by explicit choice in this connection.";

/** "1 connection", "2 connections". */
export const counted = (count: number, one: string) => `${count} ${one}${count === 1 ? "" : "s"}`;

/** What a unit says while the two passes of a read differ and it is read again (design §5.3). */
export function retryText(attempt: number | undefined): string {
  return attempt && attempt > 1 ? `catalog changing, retry ${attempt - 1}` : "";
}

/** Section 4.3: each end of a foreign key has exactly one state. */
export const endWord: Record<Exclude<EndState, "resolved">, string> = {
  "not-accessible": "a table this login cannot see",
  "outside-scope": "in another database, not loaded",
  missing: "target does not exist",
  unknown: "cannot resolve",
};

export const outcomeWord: Record<string, Word> = {
  agrees: { glyph: "=", word: "agrees", tone: "quiet" },
  differs: { glyph: "≠", word: "DIFFERS", tone: "bad" },
  "not-checked": { glyph: "–", word: "not checked", tone: "warn" },
};

/** The heading of each class of object in the explorer, in the order they stand there. */
const classTitles: Array<[objectClass: string, title: string]> = [
  ["table", "Tables"],
  ["view", "Views"],
  ["procedure", "Procedures"],
  ["function", "Functions"],
  ["synonym", "Synonyms"],
  ["sequence", "Sequences"],
  ["db-trigger", "Database triggers"],
];

/** The classes that are there, with their headings. One the window does not know comes last, under its own name. */
export function classGroups(present: Iterable<string>): Array<[objectClass: string, title: string]> {
  const left = new Set(present);
  const known = classTitles.filter(([objectClass]) => left.delete(objectClass));
  return [...known, ...[...left].map((name): [string, string] => [name, classWord[name] ?? name])];
}

/** A shortcut as it is called on this platform. Ctrl+Tab is the same on all of them. */
export const shownKeys = (keys: string) =>
  state.info?.platform.modifier === "Cmd" && !keys.endsWith("Tab") ? keys.replace("Ctrl", "Cmd") : keys;

/** An environment in full. An unset one is treated as live everywhere. */
export const environmentWord = (environment: Environment) => environment || "not set, treated as live";

export const classWord: Record<string, string> = {
  table: "table",
  view: "view",
  procedure: "procedure",
  function: "function",
  synonym: "synonym",
  sequence: "sequence",
  trigger: "trigger",
  "db-trigger": "database trigger",
  constraint: "constraint",
};
