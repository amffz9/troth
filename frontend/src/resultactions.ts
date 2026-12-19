// What can be done with a row of a result: follow its foreign keys to the rows
// they lead to, change a value, delete it, or add a row to its table. The
// program decides all of it, row by row (RowActions); the window asks when a
// row is marked and keeps the answer until the row changes.
import { dottedName } from "./text";
import { invoke, invokeHeld } from "./bridge";
import type { MenuItem } from "./menu";
import { say, sayError } from "./messages";
import { keepTab } from "./opentabs";
import { makeQueryTab, runQuery, tell } from "./queryActions";
import { openTab } from "./opentabs";
import { ask } from "./questions";
import { changed, isOpen, type QueryTab, state } from "./store";
import type { CellValue, FollowedKey, QueryRun, RowActions, RowEditKind } from "./types";
import { rowAt } from "./resultrows";

type Known = RowActions | "coming" | { error: string };

const knownOf = new WeakMap<QueryTab, Map<string, Known>>();

/** The result's count of changes, which names a row together with its index. */
const changesOf = (run: QueryRun, result: number) => run.results?.[result]?.changes ?? 0;

const keyOf = (run: QueryRun, result: number, row: number) =>
  `${run.number} ${result} ${row} ${changesOf(run, result)}`;

/** No row: what the result allows, such as adding one. */
export const NO_ROW = -1;

/** What can be done with a row; undefined until the program has said. Asking for it fetches it. */
export function actionsFor(
  tab: QueryTab,
  run: QueryRun,
  result: number,
  row: number,
): RowActions | undefined {
  if (row >= (run.results?.[result]?.rows ?? 0) || row < NO_ROW) return undefined;
  let known = knownOf.get(tab);
  if (!known) knownOf.set(tab, (known = new Map()));
  const key = keyOf(run, result, row);
  const answer = known.get(key);
  if (answer === undefined)
    void fetchActions(tab, known, key, { run: run.number, result, row, changes: changesOf(run, result) });
  return typeof answer === "object" && !("error" in answer) ? answer : undefined;
}

async function fetchActions(tab: QueryTab, known: Map<string, Known>, key: string, row: object) {
  known.set(key, "coming");
  const reply = await invokeHeld<RowActions>("rowActions", { query: tab.query, row });
  known.set(key, reply.value ?? { error: reply.error ?? "" });
  if (isOpen(tab)) changed();
}

/** Why a row cannot be acted on yet. */
const WAIT = "Troth is still finding out what can be done with this row";

/** Why the marked value cannot be changed, or undefined when it can. */
export function whyNotChange(tab: QueryTab, run: QueryRun, result: number): string | undefined {
  const { row, column } = tab.cell;
  const actions = actionsFor(tab, run, result, row);
  if (!actions) {
    const answer = knownOf.get(tab)?.get(keyOf(run, result, row));
    return typeof answer === "object" && "error" in answer ? answer.error || "Row actions unavailable" : WAIT;
  }
  return actions.change || actions.cells?.[column] || undefined;
}

// ---- menus --------------------------------------------------------------------------

/** The entries for the marked row: where its keys lead, and its changes. */
export function rowItems(tab: QueryTab, run: QueryRun, result: number): MenuItem[][] {
  const { row, column } = tab.cell;
  const ofResult = actionsFor(tab, run, result, NO_ROW);
  const add: MenuItem = {
    label: "Add a row…",
    off: ofResult ? ofResult.add || undefined : WAIT,
    run: () => startAdding(tab, run, result),
  };
  if (row >= (run.results?.[result]?.rows ?? 0)) return [[add]];
  const actions = actionsFor(tab, run, result, row);
  const links: MenuItem[] = (actions?.links ?? []).map((link) => ({
    label: link.label,
    off: link.off || undefined,
    run: () => void followKey(tab, run, result, row, link.link),
  }));
  const offChange = whyNotChange(tab, run, result);
  const changes: MenuItem[] = [
    {
      label: "Change the value",
      keys: "F2",
      off: offChange,
      run: () => startEditing(tab),
    },
    {
      label: "Set to empty text",
      off: offChange,
      run: () => void changeValue(tab, run, result, row, column, ""),
    },
    {
      label: "Set the value to NULL",
      off: offChange,
      run: () => void changeValue(tab, run, result, row, column, null),
    },
    {
      label: "Delete the row",
      keys: "Delete",
      off: actions ? actions.delete || undefined : WAIT,
      run: () => deleteRow(tab, run, result, row),
    },
    add,
  ];
  return [links, changes];
}

// ---- following a key ------------------------------------------------------------------

/** Opens the rows that a key of this row leads to in a new query, and runs it. */
export async function followKey(tab: QueryTab, run: QueryRun, result: number, row: number, link: number) {
  const reply = await invoke<FollowedKey>("followKey", {
    query: tab.query,
    wanted: { run: run.number, result, row, changes: changesOf(run, result), link },
  });
  if (!reply.value) return sayError(reply.error ?? "", `query:${tab.id}`);
  const { profile, database, title, text } = reply.value;
  const opened = makeQueryTab({ profile, db: database }, title, text);
  openTab(opened);
  await runQuery(opened);
}

// ---- changing rows ------------------------------------------------------------------------

/** The value being written into a cell, while it is. */
export interface Editing {
  original: string | null;
  run: number;
  result: number;
  row: number;
  changes: number;
  column: number;
  text: string;
}

const editingOf = new WeakMap<QueryTab, Editing>();

export const editingIn = (tab: QueryTab) => editingOf.get(tab);

/** Opens the marked value for writing, with what it holds now. */
export function startEditing(tab: QueryTab) {
  const run = tab.held?.run;
  const result = tab.shown;
  if (!run || result === "messages") return;
  const off = whyNotChange(tab, run, result);
  if (off) return say(`${off}.`, { about: "edit" });
  const { row, column } = tab.cell;
  const value = rowAt(tab, run, result, row)?.[column];
  if (value === undefined) return; // not fetched yet
  const changes = changesOf(run, result);
  editingOf.set(tab, { run: run.number, result, row, changes, column, original: value, text: value ?? "" });
  changed();
}

export function stopEditing(tab: QueryTab, focus = true) {
  editingOf.delete(tab);
  changed();
  if (focus) document.getElementById("result-grid")?.focus();
}

/** Sends what was written. The field closes; the result shows the row as the server has it now. */
export function finishEditing(tab: QueryTab) {
  const editing = editingOf.get(tab);
  const run = tab.held?.run;
  stopEditing(tab);
  if (
    !editing ||
    run?.number !== editing.run ||
    editing.text.replace(/\r\n?/g, "\n") === (editing.original ?? "").replace(/\r\n?/g, "\n") ||
    editing.changes !== changesOf(run, editing.result)
  )
    return;
  const value: CellValue = { column: editing.column, text: editing.text, null: false };
  void editRow(tab, run, editing.result, editing.row, "update", [value], editing.changes);
}

function changeValue(
  tab: QueryTab,
  run: QueryRun,
  result: number,
  row: number,
  column: number,
  text: string | null,
) {
  if (rowAt(tab, run, result, row)?.[column] === text) return;
  const value: CellValue = { column, text: text ?? "", null: text === null };
  return editRow(tab, run, result, row, "update", [value], changesOf(run, result));
}

export function deleteRow(tab: QueryTab, run: QueryRun, result: number, row: number) {
  const changes = changesOf(run, result);
  const table = run.results?.[result]?.source;
  const name = table ? dottedName(table.object) : "its table";
  ask({
    title: `Delete row ${row + 1} from ${name}`,
    text: "The row is deleted on the server. What happens then depends on the transaction mode of this query.",
    safe: "Keep the row",
    answer: { label: "Delete it", run: () => void editRow(tab, run, result, row, "delete", [], changes) },
    stillOpen: () => isOpen(tab) && tab.held?.run?.number === run.number,
  });
}

export function editRow(
  tab: QueryTab,
  run: QueryRun,
  result: number,
  row: number,
  kind: RowEditKind,
  values: CellValue[],
  changes: number,
) {
  keepTab(tab);
  return tell(tab, "editRow", { edit: { run: run.number, result, row, changes, kind, values } });
}

// ---- adding a row ---------------------------------------------------------------------------

/** The fields of a new row, while they are open below a result. */
export interface Adding {
  run: number;
  result: number;
  values: Map<number, CellValue>;
}

const addingOf = new WeakMap<QueryTab, Adding>();

export const addingIn = (tab: QueryTab) => addingOf.get(tab);

export function startAdding(tab: QueryTab, run: QueryRun, result: number) {
  addingOf.set(tab, { run: run.number, result, values: new Map() });
  changed();
  window.setTimeout(() => document.getElementById("new-row-0")?.focus());
}

export function stopAdding(tab: QueryTab) {
  addingOf.delete(tab);
  changed();
  if (state.active === tab.id) document.getElementById("result-grid")?.focus();
}

/** Sends the new row. Fields that were left empty are left out, so the server fills them in. */
export async function finishAdding(tab: QueryTab) {
  const adding = addingOf.get(tab);
  const run = tab.held?.run;
  if (!adding || run?.number !== adding.run) return stopAdding(tab);
  const values = [...adding.values.values()].filter((value) => value.null || value.text !== "");
  const changes = changesOf(run, adding.result);
  if (await editRow(tab, run, adding.result, 0, "insert", values, changes)) stopAdding(tab);
}
