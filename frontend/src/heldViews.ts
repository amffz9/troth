// Held views: everything on screen that the core holds in memory and answers
// without reading a database. These are the connection list, the names of each
// expanded database, the view of each open object and query, the
// details panel and the program's warnings.
//
// This module is the only one that writes them into the window's state. Actions
// (connect, load names, open an object...) use their own reply for
// its error and for what to do next, and then ask here for a fresh fetch. The
// rules, which keep old content from looking current:
//
//   1. One view is fetched by one request at a time. A request that comes
//      while one is running makes it run once more afterwards. So an older
//      answer can never land after a newer one.
//   2. A fetch that fails, or whose answer is overdue, marks the view as possibly
//      out of date, where the user can see it. A failed one is tried again until
//      it succeeds. Only an answer to the newest request takes the mark away.
//   3. An answer for something no longer on screen is dropped.
//   4. An event without a database concerns everything of its connection; with
//      a database, that database; with an object, that object.
//
// An object's source comes with the object, as the core holds it. Reading it
// from the database again is the user's decision and never happens here.
import { takeBackground } from "./background";
import { invokeHeld, type Reply } from "./bridge";
import { objectsToList } from "./tableParts";
import type {
  BackgroundChoices,
  ConnectionView,
  CoreEvent,
  DetailsView,
  Info,
  NamesView,
  NumberedEvent,
  ObjectView,
  QueryView,
} from "./types";
import { removeTabs } from "./opentabs";
import { placeName } from "./places";
import { closeQueriesOf, saveQueriesSoon } from "./savedQueries";
import { checkForUpdateDaily } from "./updates";
import { dbKey, keyId, kindNode, nodeParts, schemaNode } from "./ids";
import {
  changed,
  conn,
  heldNames,
  type Place,
  isOpen,
  isUnconfirmed,
  type ObjectTab,
  type QueryTab,
  state,
  samePlace,
} from "./store";

// ---- fetching one view -------------------------------------------------------

interface HeldView<T> {
  id: string;
  /** What the answer is put into, where the same id can come back for another one. */
  holder?: unknown;
  /** False once nothing on screen shows this view any more. */
  wanted(): boolean;
  ask(): Promise<Reply<T>>;
  /** Puts an answer into the state. */
  accept(value: T): void;
}

interface Fetcher {
  view: HeldView<unknown>;
  running?: Promise<void>;
  askedAgain: boolean;
  failures: number;
  retryTimer?: number;
}

const fetchers = new Map<string, Fetcher>();

/** Fetches a view. Resolves when an answer to this or a later request is in. */
function refetch<T>(heldView: HeldView<T>): Promise<void> {
  const view = heldView as HeldView<unknown>;
  const fetcher: Fetcher = fetchers.get(view.id) ?? { view, askedAgain: false, failures: 0 };
  fetchers.set(view.id, fetcher);
  fetcher.view = view;
  window.clearTimeout(fetcher.retryTimer);
  if (fetcher.running) fetcher.askedAgain = true;
  else fetcher.running = fetchUntilAnswered(fetcher);
  return fetcher.running;
}

async function fetchUntilAnswered(fetcher: Fetcher) {
  do {
    fetcher.askedAgain = false;
    const view = fetcher.view;
    if (!view.wanted()) break;
    const overdue = window.setTimeout(() => {
      state.awaited.add(view.id);
      changed();
    }, ANSWER_EXPECTED_WITHIN);
    const reply = await view.ask();
    window.clearTimeout(overdue);
    // An answer for a tab closed meanwhile is dropped, also when a new tab has
    // the same id; that one's own fetch follows. Any other answer is used, even
    // if it was asked for again: under steady events the next would be too.
    if (fetcher.view.holder === view.holder && view.wanted()) take(fetcher, reply);
  } while (fetcher.askedAgain);
  fetcher.running = undefined;
  const willRetry = fetcher.failures > 0;
  if (!fetcher.view.wanted()) forget(fetcher);
  else if (!willRetry) fetchers.delete(fetcher.view.id); // it would keep a closed tab's contents
  changed();
}

function take(fetcher: Fetcher, reply: Reply<unknown>) {
  const view = fetcher.view;
  if (reply.error === undefined) {
    view.accept(reply.value);
    fetcher.failures = 0;
    if (!fetcher.askedAgain) confirm(view.id); // else something happened since, and the next answer counts
  } else {
    state.outdated.set(view.id, reply.error);
    // Without an answer at all, contact.ts fetches everything once there is one.
    if (!reply.noAnswer) retryLater(fetcher);
  }
  changed();
}

/** Takes back every mark that says the view may be old. */
function confirm(viewId: string) {
  state.outdated.delete(viewId);
  state.awaited.delete(viewId);
}

/**
 * The core answers from memory in a few milliseconds. If it takes longer than
 * this, what is on screen no longer passes as current. Saying so at once would
 * make every mark flicker at every event.
 */
const ANSWER_EXPECTED_WITHIN = 150;

const FIRST_RETRY = 1_000;
const LONGEST_RETRY = 30_000;

function retryLater(fetcher: Fetcher) {
  const delay = Math.min(LONGEST_RETRY, FIRST_RETRY * 2 ** fetcher.failures);
  fetcher.failures++;
  window.clearTimeout(fetcher.retryTimer);
  fetcher.retryTimer = window.setTimeout(() => {
    if (fetcher.view.wanted()) void refetch(fetcher.view);
    else forget(fetcher);
  }, delay);
}

function forget(fetcher: Fetcher) {
  window.clearTimeout(fetcher.retryTimer);
  fetchers.delete(fetcher.view.id);
  confirm(fetcher.view.id);
}

// ---- the views ---------------------------------------------------------------

/** Ids of held views, for isUnconfirmed and state.outdated. A tab's view has the tab's id. */
export const CONNECTIONS = "connections";
export const DETAILS = "details";
const WARNINGS = "warnings";
export const namesId = (profileId: string, db: string) => "names:" + dbKey(profileId, db);

const always = () => true;

const infoView: HeldView<Info> = {
  id: "info",
  wanted: always,
  ask: () => invokeHeld<Info>("info"),
  accept: (info) => {
    const isFirst = !state.info;
    state.info = info;
    if (isFirst) checkForUpdateDaily();
  },
};

const backgroundView: HeldView<BackgroundChoices> = {
  id: "background",
  wanted: always,
  ask: () => invokeHeld<BackgroundChoices>("background"),
  accept: takeBackground,
};

const connectionsView: HeldView<ConnectionView[] | null> = {
  id: CONNECTIONS,
  wanted: always,
  ask: () => invokeHeld<ConnectionView[] | null>("connections"),
  accept: (list) => {
    state.conns = list ?? [];
    state.started = true;
    for (const profileId of profilesOnScreen()) if (!conn(profileId)) forgetConnection(profileId);
  },
};

const warningsView: HeldView<string[] | null> = {
  id: WARNINGS,
  wanted: always,
  ask: () => invokeHeld<string[] | null>("warnings"),
  accept: (list) => {
    const warnings = list ?? [];
    state.warnings = warnings.join("\n") === dismissedWarnings ? [] : warnings;
  },
};

/** Databases whose names the explorer shows, or is waiting to show. */
const namesWanted = new Set<string>();

function namesView(profileId: string, db: string): HeldView<NamesView> {
  const key = dbKey(profileId, db);
  return {
    id: namesId(profileId, db),
    wanted: () => namesWanted.has(key),
    ask: () => invokeHeld<NamesView>("names", { profile: profileId, database: db }),
    accept: (names) => {
      const isFirstList = !objectsToList(heldNames(profileId, db)).length;
      state.names.set(key, names);
      if (isFirstList) expandFirstSchemas(profileId, db, names);
    },
  };
}

/** Opens what most people want to see: the tables of dbo, or of every schema when there are few. */
function expandFirstSchemas(profileId: string, db: string, names: NamesView) {
  const schemas = new Set(objectsToList(names).map((row) => row.object.schema));
  for (const schema of schemas) {
    if (schemas.size > 2 && schema !== "dbo") continue;
    state.expanded.add(schemaNode(profileId, db, schema));
    state.expanded.add(kindNode(profileId, db, schema, "table"));
  }
}

function objectView(tab: ObjectTab): HeldView<ObjectView> {
  return {
    id: tab.id,
    holder: tab,
    wanted: () => isOpen(tab),
    ask: () => invokeHeld<ObjectView>("object", { profile: tab.profile, key: tab.key }),
    accept: (view) => {
      tab.held = view;
      const object = view.detail?.object;
      if (object) Object.assign(tab, { schema: object.schema, name: object.name });
    },
  };
}

function queryView(tab: QueryTab): HeldView<QueryView> {
  return {
    id: tab.id,
    holder: tab.query,
    wanted: () => isOpen(tab) && tab.query !== undefined,
    ask: () => invokeHeld<QueryView>("query", { query: tab.query }),
    accept: (view) => {
      const { profile, database: db } = view;
      const isMoved = tab.profile !== profile || tab.db !== db;
      Object.assign(tab, { held: view, profile, db });
      if (isMoved) tab.rowsOf = undefined;
      if (isMoved || conn(profile)) tab.placeWords = placeName({ profile, db });
      if (isMoved) saveQueriesSoon();
    },
  };
}

function detailsView(target: Place): HeldView<DetailsView> {
  return {
    id: DETAILS,
    holder: target,
    wanted: () => state.detailsOpen && state.details?.target === target,
    ask: () =>
      invokeHeld<DetailsView>("details", {
        profile: target.profile,
        database: target.db ?? "",
        key: target.key ?? null,
      }),
    accept: (view) => {
      state.details = { target, view };
    },
  };
}

// ---- asking for a fetch ------------------------------------------------------

/** True when the connection list, and so any "CONNECTED" in it, may be old. */
export const connectionsUnconfirmed = () => isUnconfirmed(CONNECTIONS);

export const refetchConnections = () => refetch(connectionsView);
export const refetchObject = (tab: ObjectTab) => refetch(objectView(tab));

export const refetchQuery = (tab: QueryTab) => refetch(queryView(tab));

/**
 * The core reports a failed write to its own files only in the warnings, and
 * sends no event for it. So every action that writes such a file (accept a database,
 * set an environment, delete a connection) asks for them afterwards.
 */
export const refetchWarnings = () => refetch(warningsView);

/** Fetches the names of a database and keeps them up to date from now on. */
export function refetchNames(profileId: string, db: string): Promise<void> {
  namesWanted.add(dbKey(profileId, db));
  return refetch(namesView(profileId, db));
}

/** Makes the details panel show a target. Details of the one before are gone at once. */
export function showDetailsOf(target: Place | undefined) {
  if (!target) state.details = undefined;
  else if (!samePlace(target, state.details?.target)) state.details = { target };
  changed();
  if (state.details) void refetch(detailsView(state.details.target));
}

/** Fetches every view on screen: at the start, and when events were lost. */
export async function refetchEverything() {
  await Promise.all([
    refetch(infoView),
    refetch(backgroundView),
    refetchConnections(),
    refetchWarnings(),
    ...refetchWhere(() => true),
    ...state.tabs.filter((tab) => tab.kind === "query").map(refetchQuery),
  ]);
}

// ---- core events -------------------------------------------------------------

export function applyEvents(events: NumberedEvent[]) {
  if (!events.length) return;
  if (events.some(({ event }) => !event.query)) void refetchConnections();
  for (const tab of state.tabs)
    if (tab.kind === "query" && events.some(({ event }) => concernsQuery(event, tab))) void refetchQuery(tab);
  refetchWhere((profileId, db, key) => events.some(({ event }) => concerns(event, profileId, db, key)));
  changed();
}

/**
 * Whether an event is about a place. Both can be less exact than an object:
 * an event about a connection concerns all its objects, and a view of a whole
 * connection is concerned by an event about one of them.
 */
function concerns(event: CoreEvent, profileId: string, db?: string, key?: string): boolean {
  if (event.profile !== profileId || event.query) return false;
  if (event.database && db && event.database !== db) return false;
  return !(event.key && key && keyId(event.key) !== key);
}

/** Whether a query may run also depends on its connection and on its database. */
const concernsQuery = (event: CoreEvent, tab: QueryTab) =>
  event.query ? event.query === tab.query : event.profile === tab.profile;

/** Fetches the names, object and details views whose place matches. */
function refetchWhere(matches: (profileId: string, db?: string, key?: string) => boolean): Promise<void>[] {
  const fetches: Promise<void>[] = [];
  for (const wanted of namesWanted) {
    const [profileId, db] = JSON.parse(wanted) as [string, string];
    if (matches(profileId, db)) fetches.push(refetchNames(profileId, db));
  }
  for (const tab of state.tabs) {
    if (tab.kind === "object" && matches(tab.profile, tab.key.db, keyId(tab.key)))
      fetches.push(refetchObject(tab));
  }
  const target = state.detailsOpen ? state.details?.target : undefined;
  if (target && matches(target.profile, target.db, target.key && keyId(target.key)))
    fetches.push(refetch(detailsView(target)));
  return fetches;
}

// ---- dropping ----------------------------------------------------------------

/** Takes everything of a deleted connection off the screen. */
export function forgetConnection(profileId: string) {
  closeQueriesOf(profileId);
  removeTabs((tab) => "profile" in tab && tab.profile === profileId);
  for (const wanted of [...namesWanted]) {
    if ((JSON.parse(wanted) as string[])[0] !== profileId) continue;
    namesWanted.delete(wanted);
    state.names.delete(wanted);
    state.namesBusy.delete(wanted);
  }
  for (const node of [...state.expanded]) {
    if (nodeParts(node).profile === profileId) state.expanded.delete(node);
  }
  if (state.selected && nodeParts(state.selected).profile === profileId) state.selected = null;
  if (state.details?.target.profile === profileId) state.details = undefined;
  state.conns = state.conns.filter((connection) => connection.profile.id !== profileId);
  changed();
}

function profilesOnScreen(): Set<string> {
  const profiles = new Set<string>();
  for (const tab of state.tabs) if ("profile" in tab && tab.profile) profiles.add(tab.profile);
  for (const wanted of namesWanted) profiles.add((JSON.parse(wanted) as string[])[0]);
  if (state.details) profiles.add(state.details.target.profile);
  return profiles;
}

let dismissedWarnings = "";

/** Hides the warnings until the core reports a different set. */
export function dismissWarnings() {
  dismissedWarnings = state.warnings.join("\n");
  state.warnings = [];
  changed();
}
