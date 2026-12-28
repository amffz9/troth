// The rows of a result. The program holds them; the window fetches a page of
// them when one comes into sight, and keeps it until the query runs again. A
// changed row (resultactions.ts) makes the pages old: they stay in sight until
// they have been fetched anew.
import { invokeHeld } from "./bridge";
import { changed, isOpen, type QueryTab } from "./store";
import type { QueryRows, QueryRun, QueryValue } from "./types";

const PAGE = 200;

interface Page {
  rows: QueryValue[][];
  /** Lengths of the values that were cut, by "row column" within the result. */
  cut: Map<string, number>;
  isComing: boolean;
  /** Fetched before a row of the result changed. */
  isOld?: boolean;
  error?: string;
}

interface HeldRows {
  run: number;
  /** How often rows of each result have changed, as the program counts it. */
  changes: string;
  pages: Map<string, Page>;
}

const heldOf = new WeakMap<QueryTab, HeldRows>();

/** A row, or undefined while it is not there yet. Asking for it fetches it. */
export function rowAt(tab: QueryTab, run: QueryRun, result: number, row: number): QueryValue[] | undefined {
  const held = heldRows(tab, run);
  const number = Math.floor(row / PAGE);
  const page = held.pages.get(`${result} ${number}`);
  const value = page?.rows[row - number * PAGE];
  // While the query runs a page can grow, so it is fetched again when a row is missing.
  const isWanted = !value || page?.isOld;
  if (isWanted && !page?.isComing && page?.error === undefined) void fetchPage(tab, held, result, number);
  return value;
}

/** How long a value is as a whole, when only its beginning is held. */
export const fullLength = (tab: QueryTab, result: number, row: number, column: number) =>
  heldOf
    .get(tab)
    ?.pages.get(`${result} ${Math.floor(row / PAGE)}`)
    ?.cut.get(`${row} ${column}`);

/** Why rows are missing, if the program refused to give them. */
export function rowsError(tab: QueryTab, result: number): string | undefined {
  for (const [key, page] of heldOf.get(tab)?.pages ?? [])
    if (key.startsWith(result + " ") && page.error) return page.error;
  return undefined;
}

export function retryRows(tab: QueryTab, result: number) {
  for (const [key, page] of heldOf.get(tab)?.pages ?? [])
    if (key.startsWith(result + " ") && page.error) {
      page.error = undefined;
      page.isOld = true;
    }
  changed();
}

// A local view must never initiate a fetch for every page of a large result.
export function loadedRows(tab: QueryTab, run: QueryRun, result: number) {
  const rows: { id: number; values: QueryValue[] }[] = [];
  for (const [key, page] of heldRows(tab, run).pages) {
    if (!key.startsWith(result + " ") || page.isOld || page.error) continue;
    const start = Number(key.split(" ")[1]) * PAGE;
    page.rows.forEach((values, i) => rows.push({ id: start + i, values }));
  }
  return rows.sort((a, b) => a.id - b.id);
}

/** Every row of a result, for copying, and how many values are cut. Undefined when they cannot all be had. */
export async function allRows(tab: QueryTab, run: QueryRun, result: number) {
  const count = run.results?.[result]?.rows ?? 0;
  const rows: QueryValue[][] = [];
  let cut = 0;
  while (rows.length < count) {
    const reply = await ask(tab, run.number, result, rows.length, PAGE);
    if (!reply.value?.rows?.length) return undefined;
    rows.push(...reply.value.rows);
    cut += reply.value.cut?.length ?? 0;
  }
  return { rows, cut };
}

function heldRows(tab: QueryTab, run: QueryRun): HeldRows {
  let held = heldOf.get(tab);
  const changes = (run.results ?? []).map((result) => result.changes).join(" ");
  if (held?.run !== run.number) {
    held = { run: run.number, changes, pages: new Map() };
    heldOf.set(tab, held);
  } else if (held.changes !== changes) {
    held.changes = changes;
    for (const page of held.pages.values()) page.isOld = true;
    void fetchOldPages(tab, held);
  }
  return held;
}

/**
 * Fetches anew every page that was held when a row changed, one after another.
 * Find, filter and sort work on the held pages (loadedRows), so without this
 * they would see only the pages that came into sight since the change.
 */
async function fetchOldPages(tab: QueryTab, held: HeldRows) {
  for (const id of [...held.pages.keys()]) {
    if (!isOpen(tab) || heldOf.get(tab) !== held) return;
    const page = held.pages.get(id);
    if (!page?.isOld || page.isComing || page.error !== undefined) continue;
    const [result, number] = id.split(" ").map(Number);
    await fetchPage(tab, held, result, number);
  }
}

async function fetchPage(tab: QueryTab, held: HeldRows, result: number, number: number) {
  const id = `${result} ${number}`;
  const before = held.pages.get(id);
  held.pages.set(id, { rows: before?.rows ?? [], cut: before?.cut ?? new Map(), isComing: true });
  const changesAsked = held.changes;
  const reply = await ask(tab, held.run, result, number * PAGE, PAGE);
  if (!isOpen(tab) || heldOf.get(tab) !== held) return; // it has run again meanwhile
  held.pages.set(id, {
    // A row that changed while the page was on its way makes the page old again.
    isOld: held.changes !== changesAsked || undefined,
    rows: reply.value?.rows ?? before?.rows ?? [],
    cut: new Map((reply.value?.cut ?? []).map(({ row, column, length }) => [`${row} ${column}`, length])),
    isComing: false,
    error: reply.error,
  });
  changed();
}

const ask = (tab: QueryTab, run: number, result: number, from: number, count: number) =>
  invokeHeld<QueryRows>("queryRows", { query: tab.query, rows: { run, result, from, count } });
