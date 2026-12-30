// One result as a table. Only the rows in sight are drawn. One value is always
// marked; the arrow keys move the mark, and the foot shows that value in full.
// No value, an empty text and the word NULL are three different things and look
// like it. Enter or F2 opens the marked value for writing, when its row can be
// changed (resultactions.ts).
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { nameOfKey } from "./keys";
import { openMenuFor, runShortcut } from "./menu";
import { nextLimit, ranPart, runForMoreRows } from "./queryActions";
import { copyCell, copyView, resultMenu } from "./querymenu";
import {
  actionsFor,
  type Editing,
  editingIn,
  finishEditing,
  NO_ROW,
  startEditing,
  stopEditing,
} from "./resultactions";
import { ResultForms } from "./resultform";
import { fullLength, holdAllRows, holdsAllRows, loadedRows, retryRows, rowAt, rowsError } from "./resultrows";
import { changed, type QueryTab } from "./store";
import { isEditedSinceRun } from "./sqleditor";
import { dottedName, vis } from "./text";
import type { QueryColumn, QueryResult, QueryRun, QueryValue } from "./types";
import { Icon } from "./icons";
import { Btn, T } from "./ui";

import { sizes } from "./layout";
import { counted } from "./words";
const OVERSCAN = 10;

/** What stands over a column such as that of SELECT 1. */
const NO_NAME = "no name";

/** In characters. */
const NARROWEST = 5;
const WIDEST = 44;
/** The widths follow from the first rows, so that they stay the same while the table scrolls. */
const ROWS_MEASURED = 100;

type Sort = { column: number; direction: 1 | -1 };

export function ResultGrid(props: {
  tab: QueryTab;
  run: QueryRun;
  index: number;
  tools: boolean;
  setTools: (open: boolean) => void;
  viewer: boolean;
  closeViewer: () => void;
}) {
  const { tab, run, index } = props;
  const { result: rowHeight, header: headHeight } = sizes();
  const box = useRef<HTMLDivElement>(null);
  const [top, setTop] = useState(0);
  const [height, setHeight] = useState(600);
  const result = run.results![index];
  const columns = result.columns ?? [];
  const { cell } = tab;
  const { tools, setTools, viewer } = props;
  const [scope, setScope] = useState(-1);
  const [filter, setFilter] = useState("");
  const [message, setMessage] = useState("");
  const [view, setView] = useState<{
    ids: number[];
    changes: number | undefined;
    term: string;
    field: number;
    sort?: Sort;
    searched: number;
  }>();
  const ids = view?.changes === result.changes ? view?.ids : undefined;
  const count = ids?.length ?? result.rows;
  const position = (id: number) => (ids ? ids.indexOf(id) : id);
  const [sizesByColumn, setSizes] = useState<Record<number, number>>({});

  useLayoutEffect(() => {
    const element = box.current!;
    if (tab.cell.row > 0) {
      element.scrollTop = Math.max(
        0,
        tab.cell.row * rowHeight - (element.clientHeight - headHeight - rowHeight) / 2,
      );
      setTop(element.scrollTop);
    }
    const observer = new ResizeObserver(() => setHeight(element.clientHeight));
    observer.observe(element);
    return () => observer.disconnect();
  }, [rowHeight, headHeight]);
  useLayoutEffect(() => {
    box.current?.querySelector(".marked")?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [cell.row, cell.column]);

  const inSight = Math.max(1, Math.floor((height - headHeight) / rowHeight));
  const first = Math.max(0, Math.floor(top / rowHeight) - OVERSCAN);
  const last = Math.min(count, Math.ceil((top + height) / rowHeight) + OVERSCAN);
  const rows = Array.from({ length: Math.max(0, last - first) }, (_, i) => ids?.[first + i] ?? first + i);
  const widths = useWidths(tab, run, index, columns).map((width, i) => sizesByColumn[i] ?? width);
  const resize = (i: number, width: number) =>
    setSizes((old) => ({ ...old, [i]: Math.max(48, Math.min(1600, width)) }));
  const editing = editingIn(tab);
  const isEditing = (row: number, column: number) =>
    editing?.run === run.number &&
    editing.result === index &&
    editing.row === row &&
    editing.column === column;
  // Asked for now, so that the menu knows what can be done when it opens.
  actionsFor(tab, run, index, NO_ROW);
  if (cell.row < result.rows) actionsFor(tab, run, index, cell.row);

  const mark = (row: number, column: number, order = ids) => {
    if (editing && (editing.row !== row || editing.column !== column)) stopEditing(tab);
    tab.cell = {
      row: Math.max(0, Math.min(result.rows - 1, row)),
      column: Math.max(0, Math.min(columns.length - 1, column)),
    };
    // A row far away is not drawn yet, so the table is scrolled to where it will be.
    const element = box.current!;
    const place = (order ? order.indexOf(tab.cell.row) : tab.cell.row) * rowHeight;
    if (place < element.scrollTop) element.scrollTop = place;
    else if (place > element.scrollTop + (inSight - 1) * rowHeight)
      element.scrollTop = place - (inSight - 1) * rowHeight;
    changed();
  };

  const active = ids ? view : undefined;
  const reset = () => {
    setView(undefined);
    setMessage("");
    setFilter("");
    setScope(-1);
    box.current!.scrollTop = cell.row * rowHeight;
    box.current?.focus();
  };
  const asked = useRef(0); // only the last thing asked for is done
  useEffect(() => () => void asked.current++, []);
  async function apply(action: "find" | "filter" | "sort", sort: Sort | null | undefined = active?.sort) {
    const mine = ++asked.current;
    if (!holdsAllRows(tab, run, index)) {
      setMessage(`Reading all ${counted(result.rows, "row")}…`);
      const error = await holdAllRows(tab, run, index);
      if (mine !== asked.current) return;
      if (error) {
        setMessage(error);
        setTools(true);
        return;
      }
    }
    const { row: markedRow } = tab.cell;
    const all = loadedRows(tab, run, index);
    const term = action === "sort" ? (active?.term ?? "") : filter;
    const field = action === "sort" ? (active?.field ?? -1) : scope;
    const needle = term.toLowerCase();
    const matches = all.flatMap(({ id, values }) => {
      const hit = values.findIndex(
        (value, i) => (field === -1 || field === i) && (value ?? "NULL").toLowerCase().includes(needle),
      );
      return hit < 0 ? [] : [{ id, values, hit }];
    });
    if (action === "find") {
      const positions = ids && new Map(ids.map((id, i) => [id, i]));
      const rank = (id: number) => (positions ? (positions.get(id) ?? -1) : id);
      const options = matches.filter((m) => rank(m.id) >= 0).sort((a, b) => rank(a.id) - rank(b.id));
      const next = options.find((m) => rank(m.id) > rank(markedRow)) ?? options[0];
      if (!next) {
        setMessage("No match in this view.");
        return;
      }
      mark(next.id, next.hit);
      setMessage(`${options.indexOf(next) + 1} of ${options.length} matches`);
      return;
    }
    if (!matches.length) {
      setMessage("No matches · view unchanged");
      setTools(true);
      return;
    }
    setMessage("");
    if (!term && !sort) {
      reset();
      return;
    }
    if (sort) {
      const { column, direction } = sort;
      const numeric = isNumeric(columns[column].type);
      const compare = new Intl.Collator(undefined, { numeric: true }).compare;
      matches.sort((a, b) => {
        const x = a.values[column],
          y = b.values[column];
        if (x === y) return 0;
        if (x === null || y === null) return x === null ? 1 : -1;
        return direction * ((numeric ? Number(x) - Number(y) : 0) || compare(x, y));
      });
    }
    const order = matches.map((m) => m.id);
    setView({
      ids: order,
      searched: all.length,
      // As it is now: a row can have changed while the others were read.
      changes: tab.held?.run?.results?.[index]?.changes,
      term,
      field,
      sort: sort ?? undefined,
    });
    mark(order[0], sort?.column ?? matches[0].hit, order);
    box.current!.scrollTop = 0;
  }
  const sortBy = (column: number) => {
    const direction = active?.sort?.column === column ? active.sort.direction : 0;
    void apply("sort", direction === -1 ? null : { column, direction: direction === 1 ? -1 : 1 });
  };
  const onKeyDown = (event: KeyboardEvent) => {
    // Keys in a button or on a resize handle are for that, and not for the marked row.
    const within = event.target !== box.current && event.target instanceof HTMLElement ? event.target : null;
    if (within instanceof HTMLButtonElement || within?.classList.contains("resize-column")) return;
    if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "f") {
      event.preventDefault();
      setTools(true);
      requestAnimationFrame(() => document.getElementById("result-find")?.focus());
      return;
    }
    const isFar = event.ctrlKey || event.metaKey;
    const { column } = cell;
    const row = position(cell.row);
    const move = (to: number, col: number) => mark(ids?.[Math.max(0, Math.min(count - 1, to))] ?? to, col);
    const steps: Record<string, () => void> = {
      ArrowUp: () => move(row - 1, column),
      ArrowDown: () => move(row + 1, column),
      ArrowLeft: () => move(row, column - 1),
      ArrowRight: () => move(row, column + 1),
      PageUp: () => move(row - inSight, column),
      PageDown: () => move(row + inSight, column),
      Home: () => move(isFar ? 0 : row, 0),
      End: () => move(isFar ? count - 1 : row, columns.length - 1),
    };
    const keys = nameOfKey(event);
    if (isFar && event.key.toLowerCase() === "c") {
      if (window.getSelection()?.toString()) return;
      copyCell(tab, run, index);
    } else if (event.key in steps && !event.altKey) steps[event.key]();
    else if (keys === "Enter" || keys === "F2") startEditing(tab);
    else if (!runShortcut(resultMenu(tab, run, index), keys, ["Delete"])) return;
    event.preventDefault();
  };

  const error = rowsError(tab, index);
  const selected = viewer && cell.row < result.rows ? rowAt(tab, run, index, cell.row) : undefined;
  const cut = fullLength(tab, index, cell.row, cell.column);
  return (
    <>
      {tools && (
        <div class="grid-tools">
          <label class="grid-search">
            <Icon name="search" />
            <input
              id="result-find"
              type="search"
              aria-label="Find in these rows"
              placeholder="Find in these rows"
              value={filter}
              onInput={(e) => {
                setFilter(e.currentTarget.value);
                setMessage("");
              }}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  e.preventDefault();
                  void apply("find");
                }
                if (e.key === "Escape") {
                  setTools(false);
                  box.current?.focus();
                }
              }}
            />
          </label>
          <select
            aria-label="Search column"
            value={scope}
            onChange={(e) => {
              setScope(Number(e.currentTarget.value));
              setMessage("");
            }}
          >
            <option value="-1">All columns</option>
            {columns.map((column, i) => (
              <option key={i} value={i}>
                {vis(column.name || NO_NAME)}
              </option>
            ))}
          </select>
          <Btn onClick={() => void apply("find")}>Next</Btn>
          <Btn onClick={() => void apply("filter")}>Filter</Btn>
          <span role="status">{message || searchedWords(result)}</span>
          <button
            type="button"
            class="inspect-close"
            aria-label="Close search"
            onClick={() => {
              setTools(false);
              box.current?.focus();
            }}
          >
            <Icon name="close" />
          </button>
        </div>
      )}
      {active && (
        <div class="result-scope">
          <Icon name="filter" />
          <strong>
            {count.toLocaleString("en")} of {active.searched.toLocaleString("en")} rows
          </strong>
          {active.term && (
            <span>
              <T text={active.field < 0 ? "All columns" : columns[active.field].name} /> contains “
              <T text={active.term} />”
            </span>
          )}
          {active.sort && (
            <span>
              <T text={columns[active.sort.column].name} /> {active.sort.direction === 1 ? "↑" : "↓"}
            </span>
          )}
          <button
            type="button"
            class="link"
            title="Copy these rows in display order with column names"
            onClick={() => copyView(tab, run, index, active.ids)}
          >
            Copy view
          </button>
          <button type="button" class="link" onClick={reset}>
            Reset view
          </button>
        </div>
      )}
      <div class="result-workspace">
        <div
          ref={box}
          id="result-grid"
          class="result-grid"
          role="grid"
          tabIndex={0}
          aria-label={`Result ${index + 1}`}
          aria-rowcount={count + 1}
          aria-colcount={columns.length}
          aria-activedescendant={result.rows ? "marked-cell" : undefined}
          onScroll={(event) => setTop(event.currentTarget.scrollTop)}
          onKeyDown={onKeyDown}
          onContextMenu={(event) => openMenuFor(event, resultMenu(tab, run, index))}
        >
          <table style={{ width: `${NUMBER_WIDTH + widths.reduce((sum, width) => sum + width, 0)}px` }}>
            <colgroup>
              <col style={{ width: `${NUMBER_WIDTH}px` }} />
              {widths.map((width, i) => (
                <col key={i} style={{ width: `${width}px` }} />
              ))}
            </colgroup>
            <thead>
              <tr>
                <th scope="col" title="Original row number">
                  #
                </th>
                {columns.map((column, i) => (
                  <th
                    key={i}
                    scope="col"
                    aria-sort={
                      active?.sort?.column === i
                        ? active.sort.direction === 1
                          ? "ascending"
                          : "descending"
                        : undefined
                    }
                    class={isNumeric(column.type) ? "right" : ""}
                    title={vis(`${column.name || NO_NAME} ${column.type}`)}
                  >
                    <button
                      type="button"
                      class="column-sort"
                      title={vis("Sort these rows by " + (column.name || NO_NAME))}
                      onClick={() => sortBy(i)}
                    >
                      {column.name ? <T text={column.name} /> : <i>{NO_NAME}</i>}{" "}
                      <small>{vis(column.type)}</small>
                      <span class="sort-sign" aria-hidden="true">
                        {active?.sort?.column === i ? (active.sort.direction === 1 ? "↑" : "↓") : "↕"}
                      </span>
                    </button>
                    <span
                      class="resize-column"
                      role="separator"
                      aria-orientation="vertical"
                      aria-label={vis("Resize " + column.name)}
                      aria-valuenow={widths[i]}
                      aria-valuemin={48}
                      aria-valuemax={1600}
                      tabIndex={0}
                      onKeyDown={(e) => {
                        if (e.key === "ArrowLeft" || e.key === "ArrowRight") {
                          e.stopPropagation();
                          e.preventDefault();
                          resize(i, widths[i] + (e.key === "ArrowRight" ? 12 : -12));
                        }
                      }}
                      onPointerDown={(e) => {
                        const handle = e.currentTarget,
                          x = e.clientX;
                        handle.setPointerCapture(e.pointerId);
                        const move = (event: PointerEvent) => resize(i, widths[i] + event.clientX - x);
                        handle.addEventListener("pointermove", move);
                        handle.addEventListener(
                          "lostpointercapture",
                          () => handle.removeEventListener("pointermove", move),
                          { once: true },
                        );
                      }}
                    />
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              <tr aria-hidden="true" style={{ height: `${first * rowHeight}px` }} />
              {rows.map((row, offset) => {
                const values = rowAt(tab, run, index, row);
                return (
                  <tr key={row} aria-rowindex={first + offset + 2}>
                    <th scope="row" class={row === cell.row ? "current-row" : ""}>
                      {row + 1}
                    </th>
                    {columns.map((column, i) => {
                      const isMarked = row === cell.row && i === cell.column;
                      return (
                        <td
                          key={i}
                          id={isMarked ? "marked-cell" : undefined}
                          class={(isNumeric(column.type) ? "right" : "") + (isMarked ? " marked" : "")}
                          onPointerDown={() => mark(row, i)}
                          onDblClick={() => startEditing(tab)}
                        >
                          {isEditing(row, i) ? (
                            <CellField tab={tab} editing={editing!} name={column.name || NO_NAME} />
                          ) : values ? (
                            <Value value={values[i]} />
                          ) : (
                            ""
                          )}
                        </td>
                      );
                    })}
                  </tr>
                );
              })}
              <tr aria-hidden="true" style={{ height: `${(count - last) * rowHeight}px` }} />
            </tbody>
          </table>
          {!result.rows && run.state !== "running" && <p class="query-hint">The query gave no rows.</p>}
        </div>
        {viewer && count > 0 && (
          <aside class="row-inspector" aria-label="Row inspector">
            <div class="inspector-head">
              <strong>Row {cell.row + 1}</strong>
              <span class="grow" />
              {([-1, 1] as const).map((step) => {
                const target = position(cell.row) + step;
                return (
                  <button
                    key={step}
                    type="button"
                    aria-label={step === 1 ? "Next row" : "Previous row"}
                    disabled={target < 0 || target >= count}
                    onClick={() => mark(ids?.[target] ?? target, cell.column)}
                  >
                    <Icon name={step === 1 ? "forward" : "back"} />
                  </button>
                );
              })}
              <button
                type="button"
                aria-label="Close inspector"
                onClick={() => {
                  props.closeViewer();
                  box.current?.focus();
                }}
              >
                <Icon name="close" />
              </button>
            </div>
            <div class="value-view">
              <div class="value-title">
                <strong>
                  <T text={columns[cell.column]?.name || NO_NAME} />
                </strong>
                <small>{vis(columns[cell.column]?.type ?? "")}</small>
                <button
                  type="button"
                  aria-label="Copy inspected value"
                  disabled={!selected}
                  onClick={() => copyCell(tab, run, index)}
                >
                  <Icon name="copy" />
                </button>
              </div>
              {cut !== undefined && <div class="t-warn">Truncated · full length {cut}</div>}
              <pre>
                {selected ? (
                  selected[cell.column] === null || selected[cell.column] === "" ? (
                    <Value value={selected[cell.column]} />
                  ) : (
                    <T text={selected[cell.column]} ml />
                  )
                ) : (
                  "Loading…"
                )}
              </pre>
            </div>
            <div class="row-fields">
              {columns.map((col, i) => (
                <button
                  type="button"
                  key={i}
                  aria-pressed={i === cell.column}
                  onClick={() => mark(cell.row, i)}
                >
                  <T text={col.name || NO_NAME} />
                  <span>{selected ? <Value value={selected[i]} /> : "…"}</span>
                </button>
              ))}
            </div>
          </aside>
        )}
      </div>
      {error !== undefined && (
        <p class="query-hint t-bad" role="alert">
          <T text={error} /> <Btn onClick={() => retryRows(tab, index)}>Retry</Btn>
        </p>
      )}
      <ResultForms tab={tab} run={run} index={index} />
      <Foot tab={tab} run={run} index={index} />
    </>
  );
}

/** The marked value, being written. Enter sends it, Escape leaves it as it was. */
function CellField(props: { tab: QueryTab; editing: Editing; name: string }) {
  const { tab, editing } = props;
  const field = useRef<HTMLTextAreaElement>(null);
  useLayoutEffect(() => {
    field.current?.focus();
    field.current?.select();
  }, []);
  return (
    <textarea
      ref={field}
      id="cell-field"
      class="cell-field"
      rows={1}
      spellcheck={false}
      autocomplete="off"
      aria-label={vis(`New value of ${props.name}`)}
      value={editing.text}
      onBlur={() => {
        // Going to another program and back keeps what is being written.
        if (!document.hasFocus()) return;
        if (editingIn(tab) === editing) stopEditing(tab, false);
      }}
      onInput={(event) => (editing.text = event.currentTarget.value)}
      onKeyDown={(event) => {
        event.stopPropagation(); // the arrows move in the text, not between values
        if (
          event.key === "Enter" &&
          !event.shiftKey &&
          !event.isComposing &&
          !event.ctrlKey &&
          !event.metaKey
        )
          void finishEditing(tab);
        else if (event.key === "Escape") stopEditing(tab);
        else return;
        event.preventDefault();
      }}
    />
  );
}

function Value(props: { value: QueryValue }) {
  if (props.value === null)
    return (
      <i class="no-value" title="No value">
        NULL
      </i>
    );
  if (props.value === "")
    return (
      <i class="no-value is-empty" title="A text of length 0">
        empty text
      </i>
    );
  return <T text={props.value} />;
}

const isNumeric = (type: string) =>
  /^((big|small|tiny)?int|decimal|numeric|(small)?money|float|real)\b/i.test(type);

/** What find and filter look through: "Searches all 19 rows". */
const searchedWords = ({ rows, more }: QueryResult) =>
  `Searches ${more ? "the first" : "all"} ${rows.toLocaleString("en")} rows${more ? " that were read" : ""}`;

// ---- widths ---------------------------------------------------------------------------

const NUMBER_WIDTH = 60;
const CHARACTER = 7.4;
const PADDING = 25;

function useWidths(tab: QueryTab, run: QueryRun, index: number, columns: QueryColumn[]): number[] {
  const measured = useRef<{ rows: number; widths: number[] }>({ rows: -1, widths: [] });
  const rows = Math.min(ROWS_MEASURED, run.results![index].rows);
  const held = Array.from({ length: rows }, (_, row) => rowAt(tab, run, index, row)).filter((row) => !!row);
  if (held.length > measured.current.rows) {
    const widths = columns.map(({ name, type }, i) => {
      const title = (name || NO_NAME).length + type.length + 4;
      const longest = Math.max(title, ...held.map((row) => row[i]?.length || 6));
      return Math.round(Math.min(WIDEST, Math.max(NARROWEST, longest)) * CHARACTER + PADDING);
    });
    measured.current = { rows: held.length, widths };
  }
  return measured.current.widths;
}

// ---- the foot ---------------------------------------------------------------------------

/** That more rows exist, and the marked value as far as the table cannot show it. */
function Foot(props: { tab: QueryTab; run: QueryRun; index: number }) {
  const { tab, run, index } = props;
  const result = run.results![index];
  const about = aboutMarked(tab, run, index);
  const hasMore = result.more && run.state !== "running";
  const { source } = result;
  const isEdited = isEditedSinceRun(tab);
  if (!hasMore && !about && !source) return null;
  return (
    <div class="result-foot">
      {source && (
        <span class="result-source">
          Rows of <T text={dottedName(source.object)} cls="id" />.{" "}
          {source.fixed && <T text={source.fixed} cls="quiet" />}
        </span>
      )}
      {hasMore && (
        <>
          <span>
            <b>More rows exist.</b> These are the first {result.rows.toLocaleString("en")}.
          </span>
          {nextLimit(tab) > run.limit && (
            <Btn onClick={() => runForMoreRows(tab)} title={isEdited ? vis(ranPart(tab)) : undefined}>
              {`${isEdited ? "Run the earlier SQL" : "Run again"} for ${nextLimit(tab).toLocaleString("en")}`}
            </Btn>
          )}
        </>
      )}
      <span class="grow" />
      {about && (
        <span class="marked-value">
          <T text={about} />
        </span>
      )}
    </div>
  );
}

const FITS = 24;

function aboutMarked(tab: QueryTab, run: QueryRun, index: number): string | undefined {
  const { row, column } = tab.cell;
  const result = run.results![index];
  const name = result.columns?.[column]?.name || NO_NAME;
  const values = row < result.rows ? rowAt(tab, run, index, row) : undefined;
  const value = values?.[column];
  if (value === undefined) return undefined;
  if (value === null) return `${name}: no value (NULL)`;
  if (value === "") return `${name}: a text of length 0`;
  if (value.toUpperCase() === "NULL") return `${name}: the text “${value}”, 4 characters`;
  const length = fullLength(tab, index, row, column);
  if (length !== undefined)
    return `${name}: ${value}… (the first ${value.length.toLocaleString("en")} of ${length.toLocaleString("en")} characters)`;
  return value.length > FITS ? `${name}: ${value}` : undefined;
}
