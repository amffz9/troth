// Window state. It caches only what the core returned, to draw it; it keeps no
// structure of its own and decides nothing. Reloading the window loses nothing.
// What the core holds (connections, names, object views and so on) is written
// here by heldViews.ts only.
import { useLayoutEffect, useState } from "preact/hooks";
import type { EditorState, StateEffect } from "@codemirror/state";
import type { ConnectionDraft } from "./connectionDraft";
import type { ChangeDraft } from "./changedraft";
import type {
  BackgroundChoices,
  CertificateChange,
  ChangeOptions,
  ConnectionView,
  DatabaseView,
  DetailsView,
  EngineInfo,
  Info,
  UpdateStatus,
  NamesView,
  ObjectKey,
  ObjectView,
  PlanOutcome,
  PlanView,
  QueryView,
  VerifyView,
} from "./types";
import type { OpenMenu } from "./menu";
import type { OpenPalette } from "./palette";
import type { Message } from "./messages";
import type { Question } from "./questions";
import type { Wait } from "./waits";
import type { EditorsView, MCPState } from "./types";
import { dbKey, keyFromId, keyId, nodeParts } from "./ids";
import { argumentsOf, qualifiedName } from "./text";
import { defaultSettings, type Settings } from "./settings";

/** The ways to look at an object. */
export type ObjectViewName = "structure" | "source" | "neighbours";

export interface ObjectTab {
  id: string;
  kind: "object";
  /** The next object opened in the same database takes its place, unless the user keeps it. */
  isPreview: boolean;
  profile: string;
  key: ObjectKey;
  /** The name now, from the latest detail, and in full the one the tab was opened under. */
  schema: string;
  name: string;
  openedAs: string;
  /** As last fetched. Read it through viewOf, which knows whether it may be shown. */
  held?: ObjectView;
  error?: string;
  busy: boolean;
  sub: ObjectViewName;
  sourceError?: string;
  sourceBusy?: boolean;
  /** What is looked for in its source, while the field for that is open. */
  find?: string;
}
/** The page of a database. What it shows is in the connection list and the names. */
export interface OverviewTab {
  id: string;
  kind: "overview";
  profile: string;
  db: string;
}
/** "What to look at", over all connections. */
export interface AttentionTab {
  id: string;
  kind: "attention";
}
/** The settings of the window. */
export interface SettingsTab {
  id: string;
  kind: "settings";
}
export interface CertificateTab {
  id: string;
  kind: "certificate";
  profile: string;
  /** The change exactly as it was shown to the user. Only this can be accepted. */
  shown: CertificateChange;
  isAccepted: boolean;
  error?: string;
  busy: boolean;
}
export interface ConnectionTab {
  id: string;
  kind: "connection";
  profile?: string;
  draft: ConnectionDraft;
  password: string;
  savePassword: boolean;
  removeStoredPassword?: boolean;
  error?: string;
  busy: boolean;
  confirmDelete: boolean;
  /** The field that gets the focus when the form is shown. */
  focus?: "password" | "databases" | "host" | "file" | "idle";
  /** True once the user chose the colour or glyph; until then both are suggested. */
  swatchChosen: boolean;
  /** True once the user typed a port; until then it follows the engine. */
  portTyped?: boolean;
  idleEnabled?: boolean;
  /** Whether the form asks before it forgets the connection's query texts. */
  confirmForget?: boolean;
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
/** A query. Its text is kept here; its session, its results and its transaction are in the program. */
export interface QueryTab {
  id: string;
  kind: "query";
  title: string;
  /** Shows the first rows of a table. The next one takes its place, until somebody writes in it. */
  isPreview: boolean;
  /** That table, which the explorer then marks. */
  rowsOf?: ObjectKey;
  /** The table that the title names, as the text writes it. The title goes with it. */
  titledFor?: string;
  /** Where it runs. A USE in its text can change that. */
  profile: string;
  db: string;
  /** The same in words, for when the connection is removed. */
  placeWords: string;
  /** The text, the cursor, and what can be undone. */
  editor: EditorState;
  scroll?: StateEffect<unknown>;
  /** How much of the page the text takes, in percent. */
  split: number;
  /**
   * Set when an assistant suggested the text: what it called itself, and why, in its own words.
   * fromBefore marks a tab of an earlier run of Troth, of which it is not known whether its text ran.
   */
  suggestedBy?: { assistant: string; why: string; fromBefore?: boolean };
  /** What the program calls it, once it knows of it. */
  query?: string;
  held?: QueryView;
  /** Why the program does not know of it. */
  error?: string;
  /** What was run last, to run it again or to show its errors in the text. */
  startingRun?: boolean;
  ran?: { text: string; from: number; to: number };
  /** What stands below: one of the results, or the messages. */
  shown: number | "messages";
  /** The marked value of the result that is shown. */
  cell: { row: number; column: number };
}
/** A change of structure: its form, then the plan the program wrote, then how it ended. See changeActions.ts. */
export interface ChangeTab {
  id: string;
  kind: "change";
  profile: string;
  db: string;
  /** The table it is about, and its name in full; none for a new table. */
  table?: ObjectKey;
  tableName?: string;
  title: string;
  draft: ChangeDraft;
  options?: ChangeOptions;
  plan?: PlanView;
  outcome?: PlanOutcome;
  error?: string;
  busy: boolean;
}
export type Tab =
  | ObjectTab
  | ChangeTab
  | OverviewTab
  | AttentionTab
  | SettingsTab
  | CertificateTab
  | ConnectionTab
  | VerifyTab
  | QueryTab;

/** A connection, one of its databases, or an object in that. */
export interface Place {
  profile: string;
  db?: string;
  key?: ObjectKey;
}

export interface State {
  info: Info | null;
  /** The last check for a newer version, and whether one is under way. See updates.ts. */
  update: { status?: UpdateStatus; checking: boolean; problem?: string };
  conns: ConnectionView[];
  /** The engines a connection can have, as the program lists them; empty until asked. */
  engines: EngineInfo[];
  started: boolean;
  expanded: Set<string>;
  names: Map<string, NamesView>;
  namesBusy: Set<string>;
  tabs: Tab[];
  active: string | null;
  /** Open tabs, the one used last first. See trail.ts. */
  recent: Tab[];
  /** The changes of structure that are being made now, also of a tab that was closed meanwhile. */
  runningChanges: Set<ChangeTab>;
  /** What was open before and after, for Back and Forward. See trail.ts. */
  trail: { steps: Tab[]; at: number };
  /** Closed tabs and where they were, the last one closed at the end. */
  closed: Array<{ tab: Tab; index: number }>;
  /** Queries with a text that were closed, also before the last start. The last one is at the end. */
  closedQueries: Array<{ tab: QueryTab; closed: string }>;
  /** Whether the program keeps the texts of queries on disk. */
  keepsQueries: boolean;
  queryRestoreFailed: boolean;
  selected: string | null;
  area: "tree" | "content";
  detailsOpen: boolean;
  /** Whether the explorer lies over the page. Only a narrow window needs to ask; see layout.ts. */
  explorerOpen: boolean;
  settings: Settings;
  /** How Troth goes on without this window, as the program last said. See background.ts. */
  background?: BackgroundChoices;
  /** The explorer width the user chose, in pixels; see layout.ts. */
  explorerWidth: number;
  details?: { target: Place; view?: DetailsView };
  palette: OpenPalette | null;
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
  /** The program has ended and will not answer again: this window can only be read and closed. */
  programEnded?: boolean;
  /** Held views that could not be fetched again, by view id, with the reason. See heldViews.ts. */
  outdated: Map<string, string>;
  /** Held views whose fetch has been under way for longer than a moment, by view id. */
  awaited: Set<string>;
  /** What AI assistants may read, as the program last said, or why it could not say. See mcpActions.ts. */
  mcp: { view?: MCPState; error?: string };
  /** The folders editors asked to use and those approved, as the program last said. See editorActions.ts. */
  editors: { view?: EditorsView; error?: string };
  /** What is typed in the search of the settings. See settingssearch.tsx. */
  settingsSearch: string;
  /** Requests whose notice was put away with "Later"; a new request brings it back. */
  editorRequestsSeen: Set<string>;
}

export const state: State = {
  info: null,
  update: { checking: false },
  conns: [],
  engines: [],
  started: false,
  expanded: new Set(),
  names: new Map(),
  namesBusy: new Set(),
  tabs: [],
  active: null,
  recent: [],
  runningChanges: new Set(),
  trail: { steps: [], at: -1 },
  closed: [],
  closedQueries: [],
  keepsQueries: true,
  queryRestoreFailed: false,
  selected: null,
  area: "tree",
  detailsOpen: false,
  explorerOpen: false,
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
  mcp: {},
  editors: {},
  settingsSearch: "",
  editorRequestsSeen: new Set(),
};

const listeners = new Set<() => void>();
let queued = false;
let changes = 0;
export function changed() {
  changes++;
  if (queued) return;
  queued = true;
  queueMicrotask(() => {
    queued = false;
    listeners.forEach((l) => l());
  });
}
/** Tells two states apart: what is computed from the state stays right while this stays the same. */
export const changesSoFar = () => changes;

/** Re-renders the caller on every change, including changes made before it subscribed. */
export function useStore(): State {
  const [, set] = useState(0);
  const seen = changes;
  useLayoutEffect(() => {
    const listener = () => set((n) => n + 1);
    listeners.add(listener);
    if (changes !== seen) listener();
    return () => {
      listeners.delete(listener);
    };
  }, []);
  return state;
}

export function conn(profileId: string): ConnectionView | undefined {
  return state.conns.find((c) => c.profile.id === profileId);
}

/** A database as the window may show it now, wherever it is shown. */
export function dbView(profileId: string, db: string): DatabaseView | undefined {
  const listed = conn(profileId)?.databases?.find((d) => d.id === db);
  return listed && refusingOne(listed, heldNames(profileId, db)?.database);
}

/**
 * The connection list, the names and the open objects are fetched at different
 * moments, and share only the id of their database. Once the core throws away
 * everything it held for that id, because another database took its place,
 * views from before and after must not be shown together. So the content of a
 * database counts as not there until it is of the generation that is listed.
 */
function isOfListedGeneration(profileId: string, held: DatabaseView): boolean {
  const listed = conn(profileId)?.databases?.find((database) => database.id === held.id);
  return !listed || listed.generation === held.generation;
}

/** The names held for a database, as far as they belong to what the connection list shows. */
export function heldNames(profileId: string, db: string): NamesView | undefined {
  const names = state.names.get(dbKey(profileId, db));
  return names && isOfListedGeneration(profileId, names.database) ? names : undefined;
}

/** What is held of an open object, under the same condition. */
export function viewOf(tab: ObjectTab): ObjectView | undefined {
  return tab.held && isOfListedGeneration(tab.profile, tab.held.database) ? tab.held : undefined;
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

// ---- what is open ------------------------------------------------------------

export function activeTab(): Tab | undefined {
  return state.tabs.find((t) => t.id === state.active);
}

/** What a tab is about. Undefined for one that belongs to no connection yet. */
export function tabPlace(tab: Tab): Place | undefined {
  switch (tab.kind) {
    case "object":
      return { profile: tab.profile, db: tab.key.db, key: tab.key };
    case "overview":
    case "verify":
      return { profile: tab.profile, db: tab.db };
    case "change":
      return { profile: tab.profile, db: tab.db, key: tab.table };
    case "query":
      return { profile: tab.profile, db: tab.db, key: tab.rowsOf };
    case "certificate":
      return { profile: tab.profile };
    case "attention":
    case "settings":
      return undefined;
    case "connection":
      return tab.profile ? { profile: tab.profile } : undefined;
  }
}

/** The tab of an object, if it is open. */
export const openObjectTab = (profileId: string, key: ObjectKey) =>
  state.tabs.find(
    (tab): tab is ObjectTab =>
      tab.kind === "object" && tab.profile === profileId && keyId(tab.key) === keyId(key),
  );

/** "dbo.Orders": the name an open object has now. */
export const objectTitle = (tab: ObjectTab) => qualifiedName(tab.schema, tab.name) + argumentsOf(tab.key);

/** The name a tab was opened under, when the object has another name now. */
export const formerName = (tab: ObjectTab) => (tab.openedAs === objectTitle(tab) ? undefined : tab.openedAs);

/** Whether a tab is still open. An action that waited must ask before it goes on. */
export const isOpen = (tab: Tab) => state.tabs.includes(tab);

/** What the details panel is about, and what is read again. */
export function currentTarget(): Place | undefined {
  const tab = activeTab();
  if (state.area === "content" && tab) return tabPlace(tab);
  if (!state.selected) return undefined;
  const { what, profile, db, rest } = nodeParts(state.selected);
  if (db === undefined) return { profile };
  return what === "object" ? { profile, db, key: keyFromId(rest[0]) } : { profile, db };
}

/** A place as text, to tell whether two are the same. */
export const placeId = (place: Place | undefined) =>
  place ? JSON.stringify([place.profile, place.db ?? "", place.key ? keyId(place.key) : ""]) : "";
export const samePlace = (a: Place | undefined, b: Place | undefined) => placeId(a) === placeId(b);
