// What can be done with queries. A query runs in the program (internal/query);
// each action here asks for something and then fetches the query's view anew.
import { invoke, invokeHeld } from "./bridge";
import { refetchQuery } from "./heldViews";
import { say, sayError, takeBack } from "./messages";
import { noRead } from "./menuitems";
import { activate, keepTab, openTab } from "./opentabs";
import { openPalette } from "./palette";
import { placeName } from "./places";
import { focusMissingParameter, parameterValues } from "./queryparams";
import { ask } from "./questions";
import { focusEditor, newEditorState, selectionOf, textOf } from "./sqleditor";
import { selectStatement, tableName } from "./sqlnames";
import { changesSomething } from "./sqltext";
import {
  changed,
  conn,
  dbView,
  isOpen,
  openObjectTab,
  type QueryTab,
  samePlace,
  state,
  tabPlace,
  viewOf,
} from "./store";
import type { DbObject, QueryView, TransactionMode } from "./types";
import { qualifiedName } from "./text";
import { accessWord } from "./words";

export interface DatabasePlace {
  profile: string;
  db: string;
}

// ---- opening ----------------------------------------------------------------------

/** In percent of the page. The first rows of a table need little text and much room below it. */
const SPLIT = 40;
const SPLIT_FOR_ROWS = 22;

let tabsSoFar = 0;

export function makeQueryTab(place: DatabasePlace, title: string, text: string): QueryTab {
  return {
    id: `query:${++tabsSoFar}`,
    kind: "query",
    title,
    isPreview: false,
    ...place,
    placeWords: placeName(place),
    editor: newEditorState(text),
    split: SPLIT,
    shown: 0,
    cell: { row: 0, column: 0 },
  };
}

/** The lowest number that no query has, whether it is open or closed. */
export function freeTitle(): string {
  const taken = new Set(
    [...state.tabs, ...state.closedQueries.map(({ tab }) => tab)].flatMap((tab) =>
      tab.kind === "query" ? [tab.title] : [],
    ),
  );
  let number = 1;
  while (taken.has(`Query ${number}`)) number++;
  return `Query ${number}`;
}

export function newQuery(place: DatabasePlace, text = "") {
  openTab(makeQueryTab(place, freeTitle(), text));
}

/** Asks in which database, unless the connection has only one that can be read. */
export function newQueryOn(profileId: string) {
  const readable = (conn(profileId)?.databases ?? []).filter((database) => !noRead(database));
  if (readable.length === 1) newQuery({ profile: profileId, db: readable[0].id });
  else choosePlace("New query in", (place) => newQuery(place), conn(profileId)?.profile.label);
}

/** Lets the user choose a database. near is what stands in the field at first. */
export function choosePlace(purpose: string, then: (place: DatabasePlace) => void, near = "") {
  openPalette("place", near, { purpose, then });
}

/** A query that names the columns of a table if they are known, so that a new column changes nothing. */
export function queryObject(profileId: string, { key, schema, name }: DbObject) {
  const place = { profile: profileId, db: key.db };
  const table = nameInQuery(place, schema, name);
  const engine = conn(profileId)?.profile.engine ?? "sqlserver";
  if (key.class === "procedure") {
    if (engine === "sqlite") return;
    return newQuery(place, engine === "sqlserver" ? `EXEC ${table};\n` : `CALL ${table}();\n`);
  }
  const open = openObjectTab(profileId, key);
  const columns = (open && viewOf(open)?.detail?.columns) ?? [];
  newQuery(place, selectStatement(table, columns, engine) + "\n");
}

/** The first rows of a table, written as a query and run at once. */
export async function showRows(profileId: string, { key, schema, name }: DbObject) {
  const place = { profile: profileId, db: key.db };
  const titledFor = nameInQuery(place, schema, name);
  const text = `SELECT *\nFROM ${titledFor};\n`;
  const title = `Rows of ${qualifiedName(schema, name)}`;
  const isSame = (tab: QueryTab) => tab.isPreview && samePlace(tabPlace(tab), { ...place, key });
  const open = state.tabs.find((tab): tab is QueryTab => tab.kind === "query" && isSame(tab));
  if (open) {
    activate(open.id);
    if (open.startingRun || open.held?.transaction.open || open.held?.run?.state === "running") return;
  } else
    openTab({
      ...makeQueryTab(place, title, text),
      titledFor,
      isPreview: true,
      rowsOf: key,
      split: SPLIT_FOR_ROWS,
    });
  const tab = open ?? (state.tabs.find(({ id }) => id === state.active) as QueryTab);
  await runQuery(tab);
}

/** The name as it stands in a query of that database: with the database where the user wants that. */
const nameInQuery = (place: DatabasePlace, schema: string | undefined, name: string) =>
  tableName(
    state.settings.fullNames && conn(place.profile)?.engine?.crossDatabase !== false
      ? dbView(place.profile, place.db)?.name
      : undefined,
    schema,
    name,
    conn(place.profile)?.profile.engine,
  );

// ---- the query in the program --------------------------------------------------------

const asking = new WeakMap<QueryTab, Promise<string | undefined>>();

/**
 * Makes the program know of a query, if it does not yet. This neither logs in
 * nor runs anything on a database that is not live. Returns its id, or
 * undefined when that failed; the tab then says why.
 */
export function knownToProgram(tab: QueryTab): Promise<string | undefined> {
  if (tab.query !== undefined) return Promise.resolve(tab.query);
  const answer = asking.get(tab) ?? askForQuery(tab).finally(() => asking.delete(tab));
  asking.set(tab, answer);
  return answer;
}

async function askForQuery(tab: QueryTab): Promise<string | undefined> {
  const { profile, db } = tab;
  const reply = await invokeHeld<QueryView>("openQuery", { profile, database: db });
  tab.error = reply.error;
  changed();
  const query = reply.value?.id;
  if (query === undefined) return undefined;
  if (!isOpen(tab) || tab.profile !== profile || tab.db !== db) {
    void invoke("closeQuery", { query, discard: true }); // closed or moved meanwhile
    return undefined;
  }
  tab.query = query;
  await refetchQuery(tab);
  return query;
}

/** Calls a method for a query. What goes wrong is said. Returns whether it worked. */
export async function tell(
  tab: QueryTab,
  method: string,
  args: Record<string, unknown> = {},
): Promise<boolean> {
  const query = await knownToProgram(tab);
  if (query === undefined) return false;
  const reply = await invoke<QueryView>(method, { query, ...args });
  if (reply.error) sayError(reply.error, `query:${tab.id}`);
  else takeBack(`query:${tab.id}`); // such as why it could not run, now that it may
  if (isOpen(tab)) await refetchQuery(tab);
  return !reply.error;
}

// ---- running ---------------------------------------------------------------------------

/** Runs what is selected, or else everything. */
export async function runQuery(tab: QueryTab) {
  if (tab.held?.run?.state === "running")
    return say("A statement is running. Stop it first.", { tone: "warn", about: "run" });
  const text = textOf(tab);
  const selected = selectionOf(tab);
  const toRun = selected.from < selected.to ? text.slice(selected.from, selected.to) : text;
  if (!toRun.trim()) return say("There is nothing to run yet.", { about: "run" });
  await run(tab, { text, ...selected });
}

export async function runStatement(tab: QueryTab) {
  if (tab.startingRun || tab.held?.run?.state === "running") return;
  const text = textOf(tab);
  const cursor = selectionOf(tab).from;
  const engine = conn(tab.profile)?.profile.engine;
  const reply = await invoke<{ from: number; to: number }>("statementRange", { text, cursor, engine });
  if (!isOpen(tab) || textOf(tab) !== text || selectionOf(tab).from !== cursor || state.active !== tab.id)
    return;
  if (reply.error || !reply.value || reply.value.to <= reply.value.from)
    return say(reply.error || "Place the cursor in a statement.", { tone: "warn", about: "run" });
  await run(tab, { text, ...reply.value });
}

async function run(tab: QueryTab, ran: NonNullable<QueryTab["ran"]>, limit = 0) {
  if (tab.startingRun) return;
  tab.startingRun = true;
  const before = tab.ran;
  const { shown, cell } = tab;
  tab.ran = ran;
  tab.shown = 0;
  tab.cell = { row: 0, column: 0 };
  changed();
  const values = parameterValues(tab);
  try {
    if (await tell(tab, "runQuery", { input: { ...ran, limit, values } })) {
      dropWrongTitle(tab, ran.text);
      return;
    }
  } finally {
    tab.startingRun = false;
  }
  Object.assign(tab, { ran: before, shown, cell });
  focusMissingParameter(tab);
}

/** The part of the text that was run last. */
export function ranPart({ ran }: QueryTab): string {
  if (!ran) return "";
  return ran.from < ran.to ? ran.text.slice(ran.from, ran.to) : ran.text;
}

/** A title such as "Rows of dbo.Orders" goes once SQL ran that no longer names that table. */
function dropWrongTitle(tab: QueryTab, text: string) {
  const { titledFor } = tab;
  if (!titledFor) return;
  // [dbo].[Orders] and dbo.orders are the same table.
  const plain = (sql: string) => sql.replace(/[[\]"`]/g, "").toLowerCase();
  const isNamed = plain(text)
    .split(plain(titledFor))
    .some((rest, i) => i > 0 && !/^\w/.test(rest));
  if (isNamed) return;
  Object.assign(tab, { title: freeTitle(), titledFor: undefined, rowsOf: undefined });
  changed();
}

const MORE_ROWS = 5;

/** How many rows "Run again" asks for. */
export const nextLimit = (tab: QueryTab) => Math.min(100_000, (tab.held?.run?.limit ?? 0) * MORE_ROWS);

/** Runs the same text for more rows. What changes data would do that a second time, so this asks first. */
export function runForMoreRows(tab: QueryTab) {
  const { ran } = tab;
  if (!ran || nextLimit(tab) <= (tab.held?.run?.limit ?? 0)) return;
  const again = () => void run(tab, ran, nextLimit(tab));
  if (!changesSomething(ranPart(tab))) return again();
  ask({
    title: "This text may change data a second time",
    text: "More rows can only be read by running the whole text again, with every statement in it.",
    safe: "Do not run it again",
    answer: { label: "Run everything again", run: again },
    stillOpen: () => isOpen(tab) && tab.ran === ran,
  });
}

export const stopQuery = (tab: QueryTab) => tell(tab, "stopQuery");

// ---- transactions --------------------------------------------------------------------------

export const setTransactionMode = (tab: QueryTab, mode: TransactionMode) =>
  tell(tab, "setTransactionMode", { mode });

/** The focus goes to the text, so that a second Enter does not run anything again. */
export async function endTransaction(tab: QueryTab, commit: boolean) {
  if (!tab.held?.transaction.open) return say("No transaction is open.", { about: "run" });
  focusEditor();
  await tell(tab, "endTransaction", { commit });
}

export const dismissNotice = (tab: QueryTab) => tell(tab, "dismissNotice");

// ---- moving ----------------------------------------------------------------------------------

/** Why a query has to stay where it is now. */
export function cannotMove(tab: QueryTab): string | undefined {
  if (tab.held?.transaction.open) return "Commit or roll back the open transaction first";
  if (tab.held?.run?.state === "running") return "Stop the statement first";
  return undefined;
}

export function chooseOtherPlace(tab: QueryTab) {
  const off = cannotMove(tab);
  if (off) return say(`${off}.`, { tone: "warn", about: "move" });
  choosePlace(`Move ${tab.title} to`, (place) => void moveQuery(tab, place));
}

async function moveQuery(tab: QueryTab, place: DatabasePlace) {
  keepTab(tab);
  if (tab.query !== undefined) {
    if (!(await tell(tab, "moveQuery", { profile: place.profile, database: place.db }))) return;
  } else Object.assign(tab, place, { placeWords: placeName(place), error: undefined });
  activate(tab.id);
  const database = dbView(place.profile, place.db);
  const access = database ? `, ${accessWord(database.readOnly)}` : "";
  say(`${tab.title} now runs in ${placeName(place)}${access}.`, { tone: "quiet" });
}
