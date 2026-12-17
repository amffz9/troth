// Words that more than one page says. The words of a state are in states.ts.
import { state } from "./store";
import type { Environment } from "./types";

/** How serious a state is, which is its colour. The word beside it always says the same. */
export type Tone = "quiet" | "ok" | "info" | "warn" | "bad";
export const unconfirmedReason = "This was read earlier. The window cannot confirm that it is still current.";

export const unverifiedTLSReason =
  "The server's certificate is not verified: any certificate is accepted, by explicit choice in this connection.";

/** "1 connection", "2 connections". */
export const counted = (count: number, one: string) => `${count} ${one}${count === 1 ? "" : "s"}`;

/** What a unit says while the two passes of a read differ and it is read again (design §5.3). */
export function retryText(attempt: number | undefined): string {
  return attempt && attempt > 1 ? `catalog changing, retry ${attempt - 1}` : "";
}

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
