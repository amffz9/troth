// The menus of a query: of its text, and of a result.
import type { Menu, MenuItem } from "./menu";
import { expandStar } from "./expandstar";
import { copyItem } from "./menuitems";
import { placeName } from "./places";
import { say } from "./messages";
import {
  cannotMove,
  chooseOtherPlace,
  endTransaction,
  runQuery,
  runStatement,
  stopQuery,
} from "./queryActions";
import { rowItems } from "./resultactions";
import { exportItems } from "./resultexport";
import { allRows, fullLength, rowAt } from "./resultrows";
import { setSetting } from "./settings";
import { editHistory, replaceSelection, findInEditor, selectAllText, selectionOf, textOf } from "./sqleditor";
import { conn, dbView, type QueryTab, state, tabPlace } from "./store";
import type { QueryResult, QueryRun, QueryValue } from "./types";
import { copyText } from "./ui";
import { counted } from "./words";

async function editClipboard(tab: QueryTab, cut: boolean) {
  const before = tab.editor;
  try {
    const { from, to } = before.selection.main;
    if (cut && !(await copyText(before.sliceDoc(from, to))))
      return say("Could not copy the selection.", { tone: "warn" });
    const text = cut ? "" : await navigator.clipboard.readText();
    if (!replaceSelection(tab, before, text))
      say("The selection changed. The text was left alone.", { tone: "warn" });
  } catch {
    say("Clipboard unavailable. Use the keyboard shortcut in the editor.", { tone: "warn" });
  }
}

export function queryMenu(tab: QueryTab, editorOnly = false): Menu {
  const { held } = tab;
  const isRunning = held?.run?.state === "running";
  const cannotEnd = held?.transaction.open
    ? isRunning
      ? "A statement is running"
      : undefined
    : "No transaction is open";
  const { from, to } = selectionOf(tab);
  return {
    head: {
      title: tab.title,
      place: placeName(tabPlace(tab)!),
      readOnly: dbView(tab.profile, tab.db)?.readOnly,
      tag: dbView(tab.profile, tab.db)?.tag,
    },
    groups: [
      [
        {
          icon: "play",
          label: from < to ? "Run the selection" : "Run",
          keys: "Ctrl+Enter",
          off: isRunning
            ? "A statement is running"
            : held && !held.right.allow
              ? held.right.reason
              : undefined,
          run: () => void runQuery(tab),
        },
        {
          label: "Run statement at cursor",
          keys: "Ctrl+Alt+Enter",
          off: isRunning
            ? "A statement is running"
            : held && !held.right.allow
              ? held.right.reason
              : undefined,
          run: () => void runStatement(tab),
        },
        {
          label: "Stop",
          icon: "stop" as const,
          off: isRunning ? undefined : "Nothing is running",
          run: () => void stopQuery(tab),
        },
      ],
      [
        {
          label: "Commit",
          icon: "tick" as const,
          keys: "Ctrl+Shift+Enter",
          off: cannotEnd,
          run: () => void endTransaction(tab, true),
        },
        {
          label: "Rollback",
          icon: "rollback" as const,
          keys: "Ctrl+Shift+Backspace",
          off: cannotEnd,
          run: () => void endTransaction(tab, false),
        },
      ],
      [
        ...(editorOnly
          ? [
              {
                label: "Edit",
                items: [
                  { label: "Undo", keys: "Ctrl+Z", run: () => editHistory(tab, false) },
                  { label: "Redo", keys: "Ctrl+Shift+Z", run: () => editHistory(tab, true) },
                  {
                    label: "Cut",
                    keys: "Ctrl+X",
                    off: from === to ? "Nothing is selected" : undefined,
                    run: () => void editClipboard(tab, true),
                  },
                  { label: "Paste", keys: "Ctrl+V", run: () => void editClipboard(tab, false) },
                ],
              },
            ]
          : []),
        copyItem("Copy the selected text", textOf(tab).slice(from, to), {
          keys: "Ctrl+C",
          off: "Nothing is selected",
        }),
        copyItem("Copy all", textOf(tab)),
        { label: "Select all", keys: "Ctrl+A", run: () => selectAllText(tab) },
        { label: "Find in this text…", icon: "search" as const, keys: "Ctrl+F", run: findInEditor },
      ],
      [
        {
          label: "Write * out as column names",
          keys: "Alt+Enter",
          off: textOf(tab).includes("*") ? undefined : "The text has no *",
          run: () => void expandStar(tab),
        },
        moveItem(tab),
        fullNamesItem(tab.profile),
      ],
      ...(editorOnly ? [] : shownResultGroups(tab)),
    ],
  };
}

/** What can be done with the result in sight, so that the list of actions offers it too. */
function shownResultGroups(tab: QueryTab): MenuItem[][] {
  const run = tab.held?.run;
  const { shown } = tab;
  if (!run || shown === "messages" || !run.results?.[shown]) return [];
  return resultMenu(tab, run, shown).groups;
}

export const moveItem = (tab: QueryTab): MenuItem => ({
  label: "Move to another database…",
  icon: "database" as const,
  off: cannotMove(tab),
  run: () => chooseOtherPlace(tab),
});

/** Whether names are written with their database, where the connection's engine can name another one. */
export function fullNamesItem(profileId: string): MenuItem {
  const engine = conn(profileId)?.engine;
  return {
    label: `Write names as ${engine && !engine.schemas ? "Database.Table" : "Database.schema.Table"}`,
    choice: "checkbox",
    on: state.settings.fullNames,
    off:
      engine && !engine.crossDatabase
        ? `${engine.name} cannot name another database in a statement`
        : undefined,
    run: () => setSetting("fullNames", !state.settings.fullNames),
  };
}

// ---- a result -------------------------------------------------------------------------

export function resultMenu(tab: QueryTab, run: QueryRun, index: number): Menu {
  const result = run.results![index];
  const { column } = tab.cell;
  const name = result.columns?.[column]?.name;
  const hasRows = result.rows > 0;
  return {
    head: { title: `Result ${index + 1}`, place: tab.title },
    groups: [
      [
        {
          label: "Copy the value",
          icon: "copy" as const,
          keys: "Ctrl+C",
          off: hasRows ? undefined : "There is none",
          run: () => copyCell(tab, run, index),
        },
        copyItem("Copy the name of the column", name, { off: "It has no name" }),
      ],
      [
        {
          label: "Copy the row, with the names",
          icon: "copy" as const,
          off: hasRows ? undefined : "There is none",
          run: () => void copyRow(tab, run, index),
        },
        {
          label: "Copy the whole table, with the names",
          icon: "copy" as const,
          note: counted(result.rows, "row"),
          off: hasRows ? undefined : "There is none",
          run: () => void copyAll(tab, run, index),
        },
      ],
      ...rowItems(tab, run, index),
      exportItems(tab, run, index),
    ],
  };
}

export function copyCell(tab: QueryTab, run: QueryRun, index: number) {
  const { row, column } = tab.cell;
  const value = rowAt(tab, run, index, row)?.[column];
  if (value === undefined) return;
  if (value === null) return say("There is no value (NULL), so nothing was copied.");
  const length = fullLength(tab, index, row, column);
  const missing =
    length === undefined ? "" : `Only the beginning: it has ${length.toLocaleString("en")} characters.`;
  void put(value, "Copied the value.", missing);
}

function copyRow(tab: QueryTab, run: QueryRun, index: number) {
  const { row } = tab.cell;
  const values = rowAt(tab, run, index, row);
  if (!values) return;
  const cut = values.filter((_, column) => fullLength(tab, index, row, column) !== undefined).length;
  void copyRows(run.results![index], [values], cut);
}

/** Copy a local sort/filter in display order without fetching further pages. */
export function copyView(tab: QueryTab, run: QueryRun, index: number, ids: number[]) {
  const rows: QueryValue[][] = [];
  let cut = 0;
  for (const id of ids) {
    const values = rowAt(tab, run, index, id);
    if (!values) return say("This view is still loading. Nothing was copied.", { tone: "warn" });
    values.forEach((_, column) => {
      if (fullLength(tab, index, id, column) !== undefined) cut++;
    });
    rows.push(values);
  }
  void copyRows(run.results![index], rows, cut);
}

async function copyAll(tab: QueryTab, run: QueryRun, index: number) {
  const all = await allRows(tab, run, index);
  if (!all) return say("The rows could not be fetched, so nothing was copied.", { tone: "bad" });
  await copyRows(run.results![index], all.rows, all.cut);
}

/** As text that a spreadsheet understands: tabs between the values, and one line for each row. */
async function copyRows({ columns, rows: held, more }: QueryResult, rows: QueryValue[][], cut: number) {
  const names = (columns ?? []).map((column) => column.name);
  const text = [names, ...rows].map((values) => values.map(inTable).join("\t")).join("\r\n");
  const hasMore = more && rows.length === held;
  const missing = [
    hasMore && "More rows exist than these.",
    cut > 0 && `${counted(cut, "value")} too long for Troth to hold: only the beginning was copied.`,
  ].filter(Boolean);
  await put(text, `Copied: ${counted(rows.length, "row")}.`, missing.join(" "));
}

/** NULL stands as the word, as other tools do it. A value with a tab, a quote or a new line is quoted. */
const inTable = (value: QueryValue) => {
  if (value === null) return "NULL";
  return /["\t\r\n]/.test(value) ? `"${value.replaceAll('"', '""')}"` : value;
};

/** missing says what of it was not copied; that stays to be read. */
async function put(text: string, done: string, missing: string) {
  if (!(await copyText(text))) say("The text could not be copied.", { tone: "warn" });
  else if (missing) say(`${done} ${missing}`, { tone: "warn", stay: true });
  else say(done);
}
