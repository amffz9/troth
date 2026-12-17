// Window state. It caches only what the core returned, to draw it; it keeps no
// structure of its own and decides nothing. Reloading the window loses nothing.
// What the core holds (connections, names, object views and so on) is written
// here by heldViews.ts only.
import { useLayoutEffect, useState } from "preact/hooks";
import { invoke } from "./bridge";
import type {
  CertificateChange,
  ConnectionView,
  DatabaseView,
  DetailsView,
  Info,
  NamesView,
  ObjectKey,
  ObjectView,
  Profile,
  VerifyView,
} from "./types";
import type { OpenMenu } from "./menu";
import type { Message } from "./messages";
import type { Question } from "./questions";
import type { Wait } from "./waits";
import { focusSoon } from "./focus";
import { defaultSettings, type Settings } from "./settings";

export interface ObjectTab {
  id: string;
  kind: "object";
  profile: string;
  key: ObjectKey;
  /** The name now, from the latest detail, and the name the tab was opened under. */
  title: string;
  openedAs: string;
  view?: ObjectView;
  error?: string;
  busy: boolean;
  sub: "structure" | "source";
  sourceError?: string;
  sourceBusy?: boolean;
}
/** The databases of a connection that are not the ones seen before. Its data is in the connection list. */
export interface ChangedDatabasesTab {
  id: string;
  kind: "changed";
  profile: string;
  error?: string;
  busy: boolean;
}
export interface ConnectionTab {
  id: string;
  kind: "connection";
  profile?: string;
  draft: Profile;
  password: string;
  savePassword: boolean;
  /** The fields for databases named by hand, empty ones included. */
  namedDatabases: string[];
  error?: string;
  busy: boolean;
  confirmDelete: boolean;
  focus?: "password" | "label";
  /** True once the user chose the colour or glyph; until then both are suggested. */
  swatchChosen: boolean;
  /**
   * The certificate change on screen, exactly as it was shown to the user, while
   * the tab shows that instead of the form. Only this can be accepted.
   */
  certificate?: CertificateChange;
}
export interface VerifyTab {
  id: string;
  kind: "verify";
  profile: string;
  db: string;
  view?: VerifyView;
  /** Counts the runs asked for: only the last one's answer is shown. */
  run: number;
  error?: string;
  busy: boolean;
}
export type Tab = ObjectTab | ChangedDatabasesTab | ConnectionTab | VerifyTab;

/** A connection, one of its databases, or an object in that. */
export interface Place {
  profile: string;
  db?: string;
  key?: ObjectKey;
}

export interface State {
  info: Info | null;
  conns: ConnectionView[];
  started: boolean;
  expanded: Set<string>;
  names: Map<string, NamesView>;
  namesBusy: Set<string>;
  tabs: Tab[];
  active: string | null;
  selected: string | null;
  area: "tree" | "content";
  detailsOpen: boolean;
  settings: Settings;
  /** The explorer width the user chose, in pixels; see layout.ts. */
  explorerWidth: number;
  details?: { target: Place; view?: DetailsView };
  palette: null | "search" | "command";
  filter: string;
  messages: Message[];
  /** What the window asks before it does something, above the page. */
  question: Question | null;
  menu: OpenMenu | null;
  /** Calls to the program that have no answer yet. */
  waits: Wait[];
  /** Problems with the program's own files (api.Core.Warnings), until dismissed. */
  warnings: string[];
  /** Since when the program has not answered, or undefined while it does. See contact.ts. */
  contactLost?: string;
  /** Held views that could not be fetched again, by view id, with the reason. See heldViews.ts. */
  outdated: Map<string, string>;
  /** Held views whose fetch has been under way for longer than a moment, by view id. */
  awaited: Set<string>;
}

export const state: State = {
  info: null,
  conns: [],
  started: false,
  expanded: new Set(),
  names: new Map(),
  namesBusy: new Set(),
  tabs: [],
  active: null,
  selected: null,
  area: "tree",
  detailsOpen: false,
  settings: defaultSettings,
  explorerWidth: 0, // main.tsx sets it before the first drawing
  palette: null,
  filter: "",
  messages: [],
  question: null,
  menu: null,
  waits: [],
  warnings: [],
  outdated: new Map(),
  awaited: new Set(),
};

const listeners = new Set<() => void>();
let queued = false;
let version = 0;
export function changed() {
  version++;
  if (queued) return;
  queued = true;
  queueMicrotask(() => {
    queued = false;
    listeners.forEach((l) => l());
  });
}
/** Re-renders the caller on every change, including changes made before it subscribed. */
export function useStore(): State {
  const [, set] = useState(0);
  const seen = version;
  useLayoutEffect(() => {
    const listener = () => set((n) => n + 1);
    listeners.add(listener);
    if (version !== seen) listener();
    return () => {
      listeners.delete(listener);
    };
  }, []);
  return state;
}

// ---- ids -------------------------------------------------------------------
// Map keys and tree node ids. JSON arrays, so a name holding any character
// (a dot, a bracket, a newline) can never make two different places collide.

export const dbKey = (profileId: string, db: string) => JSON.stringify([profileId, db]);
export const keyId = (key: ObjectKey) =>
  JSON.stringify([
    key.db,
    key.class,
    key.id ?? "",
    key.namespace ?? "",
    key.name ?? "",
    key.signature ?? "",
    key.parent ?? "",
    key.created ?? "",
  ]);
export const connNode = (profileId: string) => JSON.stringify(["c", profileId]);
export const dbNode = (profileId: string, db: string) => JSON.stringify(["d", profileId, db]);
export const schemaNode = (profileId: string, db: string, schema: string) =>
  JSON.stringify(["s", profileId, db, schema]);
/** A line under a database that is not an object, such as a refusal. */
export const infoNode = (profileId: string, db: string, what: string) =>
  JSON.stringify(["i", profileId, db, what]);
export const objNode = (profileId: string, key: ObjectKey) => JSON.stringify(["o", profileId, keyId(key)]);

export function conn(profileId: string): ConnectionView | undefined {
  return state.conns.find((c) => c.profile.id === profileId);
}

/** A database as the window may show it now, wherever it is shown. */
export function dbView(profileId: string, db: string): DatabaseView | undefined {
  const listed = conn(profileId)?.databases?.find((d) => d.id === db);
  return listed && refusingOne(listed, state.names.get(dbKey(profileId, db))?.database);
}

/**
 * The same database can arrive in two views fetched at different moments: the
 * connection list, and a names or object view. The list is used, because it is
 * fetched on every event. But when the two disagree about the database's
 * identity or about showing its data, the one that refuses wins.
 */
export function refusingOne(listed: DatabaseView, held: DatabaseView | undefined): DatabaseView {
  return held && refuses(held) && !refuses(listed) ? held : listed;
}

const refuses = (database: DatabaseView) => !database.show.allow || database.identity !== "matching";

/**
 * True when the held view with this id may be behind the core: its last fetch
 * failed, the answer to it is overdue, or the program does not answer at all.
 * Nothing from such a view may
 * carry a current "read" mark.
 */
export function isUnconfirmed(viewId: string): boolean {
  return state.contactLost !== undefined || state.outdated.has(viewId) || state.awaited.has(viewId);
}

// ---- tabs ------------------------------------------------------------------

export function activate(id: string) {
  state.active = id;
  state.area = "content";
  changed();
  focusPanelSoon();
}

export function focusPanelSoon() {
  focusSoon(() => {
    if (state.palette) return null; // opened meanwhile, and it keeps the focus
    const tab = state.tabs.find((x) => x.id === state.active);
    if (tab?.kind === "connection" && tab.focus) return null; // the form focuses its own field
    return document.getElementById("panel");
  });
}

/** Whether a tab is still open. An action that waited must ask before it goes on. */
export const isOpen = (tab: Tab) => state.tabs.includes(tab);

export function closeTab(tabId: string | null) {
  const index = state.tabs.findIndex((tab) => tab.id === tabId);
  if (index < 0) return;
  const tab = state.tabs[index];
  if (tab.kind === "object") void invoke("closeObject", { profile: tab.profile, key: tab.key });
  removeTabs((other) => other === tab);
  if (state.active) focusPanelSoon();
  else document.getElementById("tree")?.focus();
}

/** Takes tabs away and, if the active one is among them, activates a neighbour. */
export function removeTabs(gone: (tab: Tab) => boolean) {
  const activeIndex = state.tabs.findIndex((tab) => tab.id === state.active);
  for (const tab of state.tabs) {
    if (!gone(tab)) continue;
    state.outdated.delete(tab.id);
    state.awaited.delete(tab.id);
    if (tab.kind === "connection") tab.password = "";
  }
  state.tabs = state.tabs.filter((tab) => !gone(tab));
  if (!state.tabs.some((tab) => tab.id === state.active)) {
    state.active = state.tabs[Math.min(activeIndex, state.tabs.length - 1)]?.id ?? null;
  }
  changed();
}

export function cycleTab(dir: 1 | -1) {
  if (!state.tabs.length) return;
  const i = state.tabs.findIndex((t) => t.id === state.active);
  const n = (i + dir + state.tabs.length) % state.tabs.length;
  activate(state.tabs[n].id);
}

export function activeTab(): Tab | undefined {
  return state.tabs.find((t) => t.id === state.active);
}

/** What a tab is about. Undefined for one that belongs to no connection yet. */
export function tabPlace(tab: Tab): Place | undefined {
  switch (tab.kind) {
    case "object":
      return { profile: tab.profile, db: tab.key.db, key: tab.key };
    case "verify":
      return { profile: tab.profile, db: tab.db };
    case "changed":
      return { profile: tab.profile };
    case "connection":
      return tab.profile ? { profile: tab.profile } : undefined;
  }
}

/** What the context bar and the details panel are about. */
export function currentTarget(): Place | undefined {
  const tab = activeTab();
  if (state.area === "content" && tab) return tabPlace(tab);
  if (!state.selected) return undefined;
  const parts = JSON.parse(state.selected) as string[];
  switch (parts[0]) {
    case "c":
      return { profile: parts[1] };
    case "d":
    case "s":
    case "i":
      return { profile: parts[1], db: parts[2] };
    case "o": {
      const key = keyFromId(parts[2]);
      return { profile: parts[1], db: key.db, key };
    }
  }
  return undefined;
}

/** A place as text, to tell whether two are the same. */
export const placeId = (place: Place | undefined) =>
  place ? JSON.stringify([place.profile, place.db ?? "", place.key ? keyId(place.key) : ""]) : "";
export const samePlace = (a: Place | undefined, b: Place | undefined) => placeId(a) === placeId(b);

export function keyFromId(id: string): ObjectKey {
  const [db, cls, oid, ns, name, sig, parent, created] = JSON.parse(id) as string[];
  const k: ObjectKey = { db, class: cls };
  if (oid) k.id = oid;
  if (ns) k.namespace = ns;
  if (name) k.name = name;
  if (sig) k.signature = sig;
  if (parent) k.parent = parent;
  if (created) k.created = created;
  return k;
}
