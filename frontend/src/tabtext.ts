// A tab in words: its name, its sign, and the state its name carries.
import type { IconName } from "./icons";
import { classIcon } from "./icons";
import { databaseState, type ItemState, openObjectState } from "./states";
import {
  conn,
  dbView,
  formerName,
  isUnconfirmed,
  objectTitle,
  type ObjectTab,
  refusingOne,
  type Tab,
  tabPlace,
  viewOf,
} from "./store";
import { placeName } from "./places";
import { vis } from "./text";
import type { DatabaseView } from "./types";

export function tabName(tab: Tab): string {
  switch (tab.kind) {
    case "object":
      return objectTitle(tab);
    case "verify":
      return "Verify";
    case "overview":
      return "Overview";
    case "attention":
      return "What to look at";
    case "settings":
      return "Settings";
    case "certificate":
      return "Changed certificate";
    case "query":
    case "change":
      return tab.title;
    case "connection":
      return tab.profile ? "Connection settings" : "New connection";
  }
}

const tabIcons: Record<Exclude<Tab["kind"], "object">, IconName> = {
  verify: "check",
  overview: "database",
  attention: "warn",
  settings: "gear",
  certificate: "certificate",
  connection: "plug",
  query: "query",
  change: "plus",
};

export const tabIcon = (tab: Tab): IconName =>
  tab.kind === "object" ? (classIcon[tab.key.class] ?? "info") : tabIcons[tab.kind];

/** A tab in one line, with the place it is in, for tooltips and lists. */
export function tabInFull(tab: Tab): string {
  const former = tab.kind === "object" ? formerName(tab) : undefined;
  const name = tabName(tab) + (former ? ` (was ${former})` : "");
  return vis([placeText(tab), name].filter(Boolean).join(" › "));
}

function placeText(tab: Tab): string {
  const place = tabPlace(tab);
  return place ? placeName(place) : "";
}

/** The database of an open object, as far as the window may trust either view of it. */
export function databaseOf(tab: ObjectTab): DatabaseView | undefined {
  const listed = dbView(tab.profile, tab.key.db);
  return listed ? refusingOne(listed, viewOf(tab)?.database) : viewOf(tab)?.database;
}

/** The state a tab carries beside its name. */
export function tabState(tab: Tab): ItemState | undefined {
  if (tab.kind === "object") return openObjectState(viewOf(tab), databaseOf(tab), isUnconfirmed(tab.id));
  if (tab.kind !== "verify" && tab.kind !== "overview") return undefined;
  const connection = conn(tab.profile);
  const database = dbView(tab.profile, tab.db);
  return connection && database && databaseState(connection, database);
}
