// Groups of databases that are often used together, kept under a name so that
// they can be ticked at once when an editor's folder is approved or changed.
// A group approves nothing by itself, so it is kept in the web view with the
// window's own settings and not sent to the program.
import { load, save } from "./storage";
import { changed } from "./store";

export interface DatabaseGroup {
  /** The connection whose databases these are. */
  profile: string;
  name: string;
  /** Database ids, that of the folder it was saved from included. */
  databases: string[];
}

const STORED_AS = "database-groups";

const isGroup = (one: unknown): one is DatabaseGroup => {
  const group = one as Partial<DatabaseGroup> | null;
  return (
    typeof group?.profile === "string" &&
    typeof group.name === "string" &&
    Array.isArray(group.databases) &&
    group.databases.every((id) => typeof id === "string")
  );
};

function allGroups(): DatabaseGroup[] {
  const stored = load(STORED_AS);
  return Array.isArray(stored) ? stored.filter(isGroup) : [];
}

/** The groups of a connection, by name. */
export const groupsOf = (profile: string): DatabaseGroup[] =>
  allGroups()
    .filter((group) => group.profile === profile)
    .sort((a, b) => a.name.localeCompare(b.name));

const without = (profile: string, name: string) =>
  allGroups().filter((group) => group.profile !== profile || group.name !== name);

/** Keeps a group; one of the same connection and name is replaced. */
export function saveGroup(group: DatabaseGroup) {
  save(STORED_AS, [...without(group.profile, group.name), group]);
  changed();
}

export function deleteGroup(profile: string, name: string) {
  save(STORED_AS, without(profile, name));
  changed();
}
