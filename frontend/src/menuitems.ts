// Entries that more than one menu has, and the reasons why one cannot run now.
import { connectionsUnconfirmed } from "./heldViews";
import { chooseEnvironment, environments } from "./environments";
import { openDetailsOf } from "./lookupActions";
import type { MenuItem } from "./menu";
import { say } from "./messages";
import { setSetting } from "./settings";
import { conn, dbView, type Place, state } from "./store";
import { vis } from "./text";
import type { DatabaseView } from "./types";
import { copyText } from "./ui";
import { environmentWord } from "./words";

/** Why nothing can be asked of the program now. */
export const noContact = () => (state.contactLost === undefined ? undefined : "No contact with the program");

/** Why nothing can be asked of a server now. */
export function noServer(profileId: string): string | undefined {
  const connection = conn(profileId);
  if (noContact() || connection?.transport === "connected") return noContact();
  return `${connection?.profile.label ?? "The connection"} is not connected`;
}

/** Why a database cannot be read now, in the core's words. */
export const noRead = (database: DatabaseView) =>
  noContact() ?? (database.read.allow ? undefined : (database.read.reason ?? "It cannot be read now"));

// ---- copying -------------------------------------------------------------------

const MOST_SHOWN = 60;

/** Copies the exact text. What the message shows of it has visible escapes instead. */
async function copy(text: string) {
  if (!(await copyText(text))) return say("The text could not be copied.", { tone: "warn" });
  const shown = vis(text.replaceAll("\n", " "));
  say(`Copied ${shown.length > MOST_SHOWN ? shown.slice(0, MOST_SHOWN) + "…" : shown}`);
}

/** text is a function where making it takes a while. An empty one cannot be copied, and off says why. */
export function copyItem(
  label: string,
  text: string | (() => string) | undefined,
  more: { keys?: string; off?: string; note?: string } = {},
): MenuItem {
  const { off = "There is none", ...rest } = more;
  if (!text) return { label, off, ...rest };
  return { label, run: () => void copy(typeof text === "string" ? text : text()), ...rest };
}

/** Why no query can be opened for a place. One that can be opened may still be refused when it runs. */
export function queryItem(label: string, database: DatabaseView, run: () => void): MenuItem {
  return { label, keys: "Ctrl+Q", off: noRead(database), run };
}

export const copyMenu = (...items: MenuItem[]): MenuItem => ({ label: "Copy", items });

// ---- shared entries --------------------------------------------------------------

export function environmentItem(place: Place): MenuItem {
  const profile = conn(place.profile)?.profile;
  const database = place.db === undefined ? undefined : dbView(place.profile, place.db);
  const ofConnection = profile?.environment ?? "";
  const own = database ? database.ownEnvironment : ofConnection;
  const choice = (label: string, value: MenuEnvironment): MenuItem => ({
    label,
    choice: "radio",
    on: value === own,
    run: () => chooseEnvironment(place, value),
  });
  const items = database
    ? [
        choice(`As ${profile?.label}: ${environmentWord(ofConnection)}`, ""),
        ...environments
          .filter(({ value }) => value !== "")
          .map(({ value, label }) => choice(`${label}, for ${database.name} only`, value)),
      ]
    : environments.map(({ value, label }) => choice(label, value));
  return {
    label: "Environment",
    note: environmentWord(database ? database.environment : ofConnection),
    items,
    off:
      noContact() ?? (connectionsUnconfirmed() ? "Its environment is not known for certain now" : undefined),
  };
}
type MenuEnvironment = (typeof environments)[number]["value"];

export const detailsItem = (place: Place): MenuItem => ({
  label: "How this is known",
  keys: "Ctrl+I",
  run: () => openDetailsOf(place),
});

export const groupItem = (): MenuItem => ({
  label: "Group by kind",
  choice: "checkbox",
  on: state.settings.groupByKind,
  run: () => setSetting("groupByKind", !state.settings.groupByKind),
});
