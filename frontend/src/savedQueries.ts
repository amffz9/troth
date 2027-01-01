// The texts of queries, kept by the program so that nothing somebody wrote is
// lost: not when a tab is closed, not when its connection is removed, and not
// when Troth ends. The user can turn the keeping on disk off, because a text can
// hold a secret.
import { invoke, invokeHeld } from "./bridge";
import { sayError } from "./messages";
import { dropTabs, isUnfinished, keepTab, removeTabs } from "./opentabs";
import { freeTitle, makeQueryTab } from "./queryActions";
import { onTextChange, textOf } from "./sqleditor";
import { changed, conn, type QueryTab, state } from "./store";
import type { QueryView, SavedQueries, SavedQuery } from "./types";

export const MOST_CLOSED = 50;
const SAVE_AFTER = 600;

let isRestored = false;
let saveTimer: number | undefined;
let saving = Promise.resolve();

// ---- saving -----------------------------------------------------------------------

/** Saves the texts once nothing has changed for a moment. */
export function saveQueriesSoon() {
  window.clearTimeout(saveTimer);
  saveTimer = window.setTimeout(() => void saveQueries(), SAVE_AFTER);
}

/** Saves what is still waiting to be saved, and returns once everything is. */
export async function saveQueriesNow() {
  await (saveTimer === undefined ? saving : saveQueries());
}

/** Saves after any save that is under way, so that an older text never comes last. */
function saveQueries(): Promise<void> {
  window.clearTimeout(saveTimer);
  saveTimer = undefined;
  saving = saving.then(sendQueries);
  return saving;
}

async function sendQueries() {
  if (!isRestored || state.queryRestoreFailed) return; // preserve unread texts and any recovery file
  const reply = await invoke("saveQueries", { saved: toSave() });
  if (reply.error && !reply.noAnswer) sayError(reply.error, "saved queries");
}

function toSave(): SavedQueries {
  if (!state.keepsQueries) return { off: true, queries: [] };
  const open = state.tabs.filter(
    (tab): tab is QueryTab => tab.kind === "query" && isWork(tab) && isKept(tab),
  );
  return {
    off: false,
    queries: [
      ...open.map((tab) => saved(tab, null)),
      ...state.closedQueries.filter(({ tab }) => isKept(tab)).map(({ tab, closed }) => saved(tab, closed)),
    ],
  };
}

/** A connection can be set to keep no texts on disk. The program leaves them out too. */
const isKept = (tab: QueryTab) => !conn(tab.profile)?.profile.dontKeepQueries;

const saved = (tab: QueryTab, closed: string | null): SavedQuery => ({
  title: tab.title,
  profile: tab.profile,
  database: tab.db,
  place: tab.placeWords,
  text: textOf(tab),
  closed,
  suggested: tab.suggestedBy && { assistant: tab.suggestedBy.assistant, why: tab.suggestedBy.why },
});

/** Whether somebody wrote in it. The first rows of a table are shown again as quickly as they were. */
const isWork = (tab: QueryTab) => !tab.isPreview && textOf(tab).trim() !== "";

export function setKeepsQueries(keeps: boolean) {
  state.keepsQueries = keeps;
  changed();
  void saveQueries();
}

/** Saves soon, so that a connection's setting to keep no texts takes effect on disk. */
export const keptSettingChanged = () => saveQueriesSoon();

// ---- forgetting a connection's texts ---------------------------------------------------

/**
 * What forgetting a connection's texts would touch: its open query tabs, which
 * close, its closed ones, and open tabs that stay because a statement runs or
 * a transaction is open in them.
 */
export function keptTextsOf(profileId: string) {
  const open = state.tabs.filter(
    (tab): tab is QueryTab => tab.kind === "query" && tab.profile === profileId && isWork(tab),
  );
  const staying = open.filter(isUnfinished);
  return {
    closing: open.filter((tab) => !staying.includes(tab)),
    closed: state.closedQueries.filter(({ tab }) => tab.profile === profileId).length,
    staying,
  };
}

/**
 * Forgets the texts of a connection's queries, on disk and in the window: its
 * closed tabs, and its open ones, which close without being kept. Tabs of
 * other connections, and open ones with unfinished work, are left as they are.
 */
export function forgetQueriesOf(profileId: string) {
  const { closing } = keptTextsOf(profileId);
  const ofIt = (tab: { kind: string; profile?: string }) => tab.kind === "query" && tab.profile === profileId;
  state.closedQueries = state.closedQueries.filter(({ tab }) => !ofIt(tab));
  state.closed = state.closed.filter(({ tab }) => !ofIt(tab)); // nor can they be opened again
  dropTabs(closing);
  void saveQueries();
}

// ---- closed queries ------------------------------------------------------------------

/** Keeps the text of a tab that is being closed. */
export function rememberClosed(tab: QueryTab) {
  if (!isWork(tab)) return;
  state.closedQueries = [
    ...state.closedQueries.filter((other) => other.tab !== tab),
    { tab, closed: new Date().toISOString() },
  ].slice(-MOST_CLOSED);
  saveQueriesSoon();
}

/** Called once the tab is open again. */
export function forgetClosed(tab: QueryTab) {
  state.closedQueries = state.closedQueries.filter((other) => other.tab !== tab);
  saveQueriesSoon();
}

/** Closes the queries of a connection that is gone. Their texts stay among the closed ones. */
export function closeQueriesOf(profileId: string) {
  const isOfIt = (tab: { kind: string; profile?: string }): tab is QueryTab =>
    tab.kind === "query" && tab.profile === profileId;
  const gone = state.tabs.filter(isOfIt);
  gone.forEach(rememberClosed);
  removeTabs((tab) => gone.includes(tab as QueryTab));
}

// ---- the start ------------------------------------------------------------------------

/** Brings the texts of the last time back. Nothing is run, and no database is asked anything. */
export async function restoreQueries() {
  if (isRestored) return;
  const reply = await invokeHeld<SavedQueries>("savedQueries");
  if (reply.noAnswer) return; // contact.ts comes back here once there is an answer
  if (reply.error) {
    state.queryRestoreFailed = true;
    sayError(`${reply.error} Query saving is paused until restart.`, "saved queries");
  }
  isRestored = true;
  const { off = false, queries } = reply.value ?? {};
  state.keepsQueries = !state.queryRestoreFailed && !off;
  for (const query of queries ?? []) restore(query);
  await takeUpOpenTransactions();
  state.active ??= state.tabs.at(-1)?.id ?? null;
  changed();
}

function restore(query: SavedQuery) {
  const tab = makeQueryTab({ profile: query.profile, db: query.database }, query.title, query.text);
  tab.placeWords = query.place;
  if (query.suggested) tab.suggestedBy = { ...query.suggested, fromBefore: true };
  const closed = query.closed ?? (conn(query.profile) ? undefined : new Date().toISOString());
  if (closed) state.closedQueries.push({ tab, closed });
  else state.tabs.push(tab);
}

/**
 * When the page was loaded anew while the program went on, the program still
 * has the queries from before. One with an open transaction must stay within
 * reach; the others are given up.
 */
async function takeUpOpenTransactions() {
  const before = (await invokeHeld<QueryView[]>("queries")).value ?? [];
  for (const held of before) {
    const { id, profile, database, transaction } = held;
    if (!transaction.open) {
      void invoke("closeQuery", { query: id, discard: false });
      continue;
    }
    const tab = makeQueryTab({ profile, db: database }, freeTitle(), "");
    Object.assign(tab, { query: id, held }); // closing the window looks at what is held
    state.tabs.push(tab);
  }
}

/** Called once, at the start of the window. */
export function keepQueries() {
  onTextChange((tab) => {
    keepTab(tab); // somebody works with it now
    saveQueriesSoon();
  });
  // The window is put away, or the page goes: there may be no later.
  window.addEventListener("pagehide", () => void saveQueriesNow());
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "hidden") void saveQueriesNow();
  });
}
