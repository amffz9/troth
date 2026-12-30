// What the connection form holds while it is edited. Text fields hold text, so
// also a port is whatever was typed, until the form is saved.
import type { Profile } from "./types";

export interface ConnectionDraft extends Omit<
  Profile,
  | "port"
  | "allowChanges"
  | "tag"
  | "tlsName"
  | "namedDatabases"
  | "refreshMode"
  | "file"
  | "idleMinutes"
  | "dontKeepQueries"
> {
  port: string;
  file: string;
  /** Minutes as typed; empty never ends the connection. */
  idleMinutes: string;
  dontKeepQueries: boolean;
  connectAtStart: boolean;
  allowChanges: boolean;
  tag: string;
  refreshMode: "manual" | "focus";
  tlsName: string;
  /** One for each field, empty ones included. */
  namedDatabases: string[];
}

export const draftOf = (profile: Profile): ConnectionDraft => ({
  ...profile,
  port: profile.port ? String(profile.port) : "",
  file: profile.file ?? "",
  idleMinutes: profile.idleMinutes ? String(profile.idleMinutes) : "",
  dontKeepQueries: profile.dontKeepQueries ?? false,
  connectAtStart: profile.connectAtStart ?? false,
  allowChanges: profile.allowChanges ?? false,
  tag: profile.tag ?? "",
  tlsName: profile.tlsName === profile.host && !profile.explicitTLSName ? "" : (profile.tlsName ?? ""),
  namedDatabases: [...(profile.namedDatabases ?? [])],
  onlyLoadNamed: profile.onlyLoadNamed ?? false,
  showUnselected: profile.showUnselected ?? false,
  refreshMode: profile.refreshMode ?? "focus",
});

/** The profile to save. A file-based one is named after its file when no name was typed. */
export const profileOf = (draft: ConnectionDraft, fileBased = false): Profile => ({
  ...draft,
  user: draft.windowsAuth ? "" : draft.user,
  explicitTLSName: !!draft.tlsName,
  label: draft.label.trim() || (fileBased ? fileName(draft.file) : draft.host.trim()),
  tag: draft.tag.trim(),
  port: portNumber(draft.port.trim()),
  file: draft.file.trim(),
  idleMinutes: minutes(draft.idleMinutes.trim()),
  namedDatabases: typedNames(draft.namedDatabases),
  onlyLoadNamed: !fileBased && draft.onlyLoadNamed,
});

/** The typed port, or 0, which the core refuses, for anything that is not a number. */
const portNumber = (typed: string) => (/^\d{1,5}$/.test(typed) ? Number(typed) : 0);

/** Empty is never; anything that is not a whole number is sent as -1, which the core refuses. */
const minutes = (typed: string) => (typed === "" ? 0 : /^\d{1,5}$/.test(typed) ? Number(typed) : -1);

/** The last part of a path, for a name when none was typed. */
const fileName = (path: string) => path.trim().split(/[\\/]/).pop() ?? "";

/** Exactly as typed, without the fields left empty. */
const typedNames = (names: string[]) => [...new Set(names.filter((name) => name.trim() !== ""))];

const routeFields = [
  "engine",
  "file",
  "host",
  "port",
  "tlsName",
  "tlsPolicy",
  "user",
  "windowsAuth",
] as const;
const otherFields = [
  "label",
  "colour",
  "glyph",
  "allowChanges",
  "tag",
  "namedDatabases",
  "onlyLoadNamed",
  "showUnselected",
  "refreshMode",
  "idleMinutes",
  "dontKeepQueries",
  "connectAtStart",
] as const;

/** Whether saving would reach the server in another way, which ends the session. */
export const changesRoute = (draft: ConnectionDraft, saved: Profile) => differs(routeFields, draft, saved);

export const isEdited = (draft: ConnectionDraft, saved: Profile) =>
  differs([...routeFields, ...otherFields], draft, saved);

function differs(fields: ReadonlyArray<keyof Profile>, draft: ConnectionDraft, saved: Profile): boolean {
  const [typed, before] = [profileOf(draft), profileOf(draftOf(saved))];
  return fields.some((field) => JSON.stringify(typed[field]) !== JSON.stringify(before[field]));
}

/** The fields that a refusal can be about. */
export type FormField = "host" | "port" | "user" | "password" | "label" | "glyph" | "file" | "idle";

/**
 * The core says why it refused, but not which field it means, so that is read
 * from its words. If they change, the refusal stands above the form instead:
 * it is always shown, and always in full.
 */
const wordsAboutField: Array<[FormField, RegExp]> = [
  ["port", /^the port\b/i],
  ["file", /\bfile\b/i],
  ["idle", /\bidle time\b/i],
  ["host", /\baddress\b/i],
  ["user", /^a login is required/i],
  ["password", /^a password is needed/i],
  ["glyph", /\bcolour and (a )?glyph\b/i],
  ["label", /^a label\b/i],
];

export const refusedField = (refusal: string) =>
  wordsAboutField.find(([, words]) => words.test(refusal))?.[0];
