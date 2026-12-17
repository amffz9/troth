// The display vocabulary: one word and one glyph for every state the core
// reports. Colour (the tone) is extra; the word is always shown.
import type {
  ApprovalGroup,
  Availability,
  ConnectionView,
  DatabaseView,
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
  "not-approved": { glyph: "◇", word: "NOT APPROVED", tone: "warn" },
  changed: { glyph: "⚠", word: "IDENTITY CHANGED", tone: "bad" },
  "cannot-verify": { glyph: "⚠", word: "CANNOT VERIFY", tone: "bad" },
  "not-listed": { glyph: "?", word: "NOT LISTED", tone: "warn" },
};

/** How far the reading of every object is, or nothing when all of it is read. */
export function introspectionWords(database: DatabaseView): string | undefined {
  const { running, stopping, total, current, failed, note } = database.introspection;
  if (!database.read.allow || database.names.state === "not-loaded") return undefined;
  const read = `${thousands(current)} of ${thousands(total)} objects read`;
  if (stopping) return `Stopping. ${read}.`;
  if (running) return `Reading structure: ${read}.`;
  if (current === total) return undefined;
  const notRead = failed > 0 ? ` ${thousands(failed)} could not be read.` : "";
  return `Structure: ${read}.${notRead}${note ? " " + note : ""}`;
}

const thousands = (count: number) => count.toLocaleString("en-US");

export const availabilityWord: Record<Availability, Word> = {
  online: { glyph: "", word: "", tone: "quiet" },
  "not-ready": { glyph: "⚠", word: "NOT READY", tone: "bad" },
  blocked: { glyph: "⚠", word: "BLOCKED", tone: "bad" },
  unknown: { glyph: "?", word: "AVAILABILITY UNKNOWN", tone: "warn" },
};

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

export function envWord(e: Environment): Word {
  switch (e) {
    case "dev":
      return { glyph: "", word: "DEV", tone: "quiet" };
    case "staging":
      return { glyph: "", word: "STAGING", tone: "info" };
    case "live":
      return { glyph: "", word: "LIVE", tone: "bad" };
    default:
      return { glyph: "", word: "UNSET", tone: "warn" };
  }
}
export const envTitle = (e: Environment) =>
  e === "" ? "Environment unset: treated as live" : `Environment: ${e}`;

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

export const groupWord: Record<ApprovalGroup, string> = {
  changed: "CHANGED",
  renamed: "RENAMED",
  new: "NEW",
  "cannot-verify": "CANNOT VERIFY",
  "not-listed": "NOT LISTED",
  unchanged: "UNCHANGED",
};
export const groupOrder: ApprovalGroup[] = [
  "changed",
  "renamed",
  "new",
  "cannot-verify",
  "not-listed",
  "unchanged",
];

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
