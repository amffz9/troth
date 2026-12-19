// A result as a file, or on the clipboard: CSV, TSV, JSON, or INSERT statements.
// The program writes the text and the file; the window only asks where it goes.
// Where no save dialog exists (the browser of the development server), the text
// goes to the clipboard instead, and that is said.
import { invoke, invokeHeld } from "./bridge";
import type { MenuItem } from "./menu";
import { say, sayError } from "./messages";
import { ask } from "./questions";
import { changed, isOpen, type QueryTab } from "./store";
import type { ExportChoice, Exported, ExportFormat, QueryRun } from "./types";
import { copyText } from "./ui";
import { counted } from "./words";

export const formats: Record<ExportFormat, string> = {
  csv: "CSV",
  tsv: "TSV",
  json: "JSON",
  sql: "SQL INSERT statements",
};

/** Whether CSV and TSV files begin with the mark that says UTF-8. Kept while the window is open. */
let withBOM = false;

interface Wanted {
  run: number;
  result: number;
  format: ExportFormat;
  table?: string;
}

// ---- the menu ------------------------------------------------------------------------------

export function exportItems(tab: QueryTab, run: QueryRun, result: number): MenuItem[] {
  const off = run.results?.[result]?.rows ? undefined : "There are no rows";
  const each = (to: "file" | "clipboard") =>
    (Object.keys(formats) as ExportFormat[]).map((format) => ({
      label: formats[format],
      off,
      run: () => start(tab, { run: run.number, result, format }, to),
    }));
  return [
    { label: "Export", off, items: each("file") },
    { label: "Copy as", off, items: each("clipboard") },
    {
      label: "Begin CSV and TSV files with a byte order mark",
      choice: "checkbox",
      on: withBOM,
      run: () => {
        withBOM = !withBOM;
        changed();
      },
    },
  ];
}

/** INSERT statements need a table. Without a proven one, the user names it first (resultform.tsx). */
function start(tab: QueryTab, wanted: Wanted, to: "file" | "clipboard") {
  const source = tab.held?.run?.results?.[wanted.result]?.source;
  if (wanted.format === "sql" && !source) return askForTable(tab, { ...wanted, to });
  void (to === "file" ? exportToFile(tab, wanted) : copyResult(tab, wanted));
}

// ---- the table of INSERT statements -------------------------------------------------------------

export interface TableWanted extends Wanted {
  to: "file" | "clipboard";
  text: string;
}

const tableOf = new WeakMap<QueryTab, TableWanted>();

export function tableWantedIn(tab: QueryTab) {
  const wanted = tableOf.get(tab);
  if (!wanted || tab.held?.run?.number !== wanted.run || tab.shown !== wanted.result) return undefined;
  return wanted;
}

function askForTable(tab: QueryTab, wanted: Omit<TableWanted, "text">) {
  tableOf.set(tab, { ...wanted, text: "" });
  changed();
  window.setTimeout(() => document.getElementById("insert-table")?.focus());
}

export function stopAskingForTable(tab: QueryTab) {
  tableOf.delete(tab);
  changed();
  document.getElementById("result-grid")?.focus();
}

export function tableGiven(tab: QueryTab) {
  const wanted = tableWantedIn(tab);
  if (!wanted) return;
  stopAskingForTable(tab);
  const { to, text, ...rest } = wanted;
  const named = { ...rest, table: text };
  void (to === "file" ? exportToFile(tab, named) : copyResult(tab, named));
}

// ---- to a file, or the clipboard -----------------------------------------------------------------

async function exportToFile(tab: QueryTab, wanted: Wanted) {
  const source = tab.held?.run?.results?.[wanted.result]?.source;
  // The dialog waits for the user, so there is no deadline.
  const chosen = await invoke<ExportChoice>("chooseExportFile", {
    format: wanted.format,
    name: source?.object.name ?? tab.title,
  });
  const choice = chosen.value;
  if (!choice) return sayError(chosen.error ?? "", `query:${tab.id}`);
  if (choice.noDialog)
    return copyResult(tab, wanted, "There is no save dialog here, so it went to the clipboard.");
  if (choice.cancelled || !isOpen(tab)) return;
  await write(tab, wanted, choice.path, choice.replace);
}

async function write(tab: QueryTab, wanted: Wanted, path: string, replace: boolean) {
  const reply = await invoke<Exported>("exportResult", {
    query: tab.query,
    wanted: { ...wanted, path, replace, bom: withBOM },
  });
  const done = reply.value;
  if (!done) return sayError(reply.error ?? "", `query:${tab.id}`);
  if (done.exists)
    return ask({
      title: "A file of that name is there already",
      text: done.note,
      safe: "Keep that file",
      answer: { label: "Replace it", run: () => void write(tab, wanted, path, true) },
      stillOpen: () => isOpen(tab),
    });
  tell(`Wrote ${counted(done.rows, "row")} to ${done.path}.`, done.note);
}

async function copyResult(tab: QueryTab, wanted: Wanted, why = "") {
  const reply = await invokeHeld<Exported>("resultText", { query: tab.query, wanted });
  const done = reply.value;
  if (!done) return sayError(reply.error ?? "", `query:${tab.id}`);
  if (!(await copyText(done.text))) return say("The text could not be copied.", { tone: "warn" });
  tell(
    `Copied ${counted(done.rows, "row")} as ${formats[wanted.format]}.`,
    [why, done.note].join(" ").trim(),
  );
}

function tell(done: string, note: string) {
  if (note) say(`${done} ${note}`, { tone: "warn", stay: true });
  else say(done);
}
