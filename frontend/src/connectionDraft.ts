// What the connection form holds while it is edited. Text fields hold text, so
// also a port is whatever was typed, until the form is saved.
import type { Profile } from "./types";

export interface ConnectionDraft extends Omit<
  Profile,
  "port" | "allowChanges" | "tag" | "tlsName" | "namedDatabases" | "refreshMode"
> {
  port: string;
  allowChanges: boolean;
  tag: string;
  refreshMode: "manual" | "focus";
  tlsName: string;
  /** One for each field, empty ones included. */
  namedDatabases: string[];
}

export const draftOf = (profile: Profile): ConnectionDraft => ({
  ...profile,
  port: String(profile.port),
  allowChanges: profile.allowChanges ?? false,
  tag: profile.tag ?? "",
  tlsName: profile.tlsName ?? "",
  namedDatabases: [...(profile.namedDatabases ?? [])],
  onlyLoadNamed: profile.onlyLoadNamed ?? false,
  refreshMode: profile.refreshMode ?? "focus",
});

export const profileOf = (draft: ConnectionDraft): Profile => ({
  ...draft,
  label: draft.label.trim() || draft.host.trim(),
  tag: draft.tag.trim(),
  port: portNumber(draft.port.trim()),
  namedDatabases: typedNames(draft.namedDatabases),
});

/** The typed port, or 0, which the core refuses, for anything that is not a number. */
const portNumber = (typed: string) => (/^\d{1,5}$/.test(typed) ? Number(typed) : 0);

/** Exactly as typed, without the fields left empty. */
const typedNames = (names: string[]) => [...new Set(names.filter((name) => name.trim() !== ""))];

const routeFields = ["host", "port", "tlsName", "tlsPolicy", "user"] as const;
const otherFields = [
  "label",
  "colour",
  "glyph",
  "allowChanges",
  "tag",
  "namedDatabases",
  "onlyLoadNamed",
  "refreshMode",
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
export type FormField = "host" | "port" | "user" | "password" | "label" | "glyph";

/**
 * The core says why it refused, but not which field it means, so that is read
 * from its words. If they change, the refusal stands above the form instead:
 * it is always shown, and always in full.
 */
const wordsAboutField: Array<[FormField, RegExp]> = [
  ["port", /^the port\b/i],
  ["host", /\baddress\b/i],
  ["user", /^a login is required/i],
  ["password", /^a password is needed/i],
  ["glyph", /\bcolour and (a )?glyph\b/i],
  ["label", /^a label\b/i],
];

export const refusedField = (refusal: string) =>
  wordsAboutField.find(([, words]) => words.test(refusal))?.[0];
