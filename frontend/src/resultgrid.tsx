// One result as a table. Only the rows in sight are drawn. One value is always
// marked; the arrow keys move the mark, and the foot shows that value in full.
// No value, an empty text and the word NULL are three different things and look
// like it. Enter or F2 opens the marked value for writing, when its row can be
// changed (resultactions.ts).
import { useLayoutEffect, useRef, useState } from "preact/hooks";
import { nameOfKey } from "./keys";
import { openMenuFor, runShortcut } from "./menu";
import { nextLimit, runForMoreRows } from "./queryActions";
import { copyCell, resultMenu } from "./querymenu";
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
import { fullLength, loadedRows, retryRows, rowAt, rowsError } from "./resultrows";
import { changed, type QueryTab } from "./store";
import { dottedName, vis } from "./text";
import type { QueryColumn, QueryRun, QueryValue } from "./types";
import { Icon } from "./icons";
import { Btn, T } from "./ui";

import { sizes } from "./layout";
const OVERSCAN = 10;

/** What stands over a column such as that of SELECT 1. */
const NO_NAME = "no name";

/** In characters. */
const NARROWEST = 5;
const WIDEST = 44;
/** The widths follow from the first rows, so that they stay the same while the table scrolls. */
const ROWS_MEASURED = 100;

export function ResultGrid(props: { tab: QueryTab; run: QueryRun; index: number }) {
  const { tab, run, index } = props;
  const { result: rowHeight, header: headHeight } = sizes();
  const box = useRef<HTMLDivElement>(null);
  const [top, setTop] = useState(0);
  const [height, setHeight] = useState(600);
  const result = run.results![index];
  const columns = result.columns ?? [];
  const { cell } = tab;
  const [tools, setTools] = useState(false);
  const [viewer, setViewer] = useState(false);
  const [filter, setFilter] = useState("");
  const [message, setMessage] = useState("");
  const [view, setView] = useState<{ ids: number[]; changes: number | undefined }>();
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

  const apply = (action: "find" | "filter" | "reset" | "asc" | "desc") => {
    const all = loadedRows(tab, run, index);
    const term = filter.toLowerCase();
    const matches = all.filter(({ values }) =>
      values.some((v) => (v ?? "NULL").toLowerCase().includes(term)),
    );
    if (action === "reset") {
      setView(undefined);
      setMessage("");
      setFilter("");
      box.current!.scrollTop = cell.row * rowHeight;
      return;
    }
    if (!matches.length) {
      setMessage("No match in loaded rows. View unchanged.");
      return;
    }
    if (action === "find") {
      const options = matches
        .filter(({ id }) => position(id) >= 0)
        .sort((a, b) => position(a.id) - position(b.id));
      const next = options.find(({ id }) => position(id) > position(cell.row)) ?? options[0];
      if (!next) {
        setMessage("No match in this view.");
        return;
      }
      mark(
        next.id,
        next.values.findIndex((v) => (v ?? "NULL").toLowerCase().includes(term)),
      );
      setMessage(`${options.length} matching loaded rows`);
      return;
    }
    if (action !== "filter") {
      const compare = new Intl.Collator(undefined, { numeric: true }).compare;
      const value = (r: (typeof matches)[number]) => r.values[cell.column];
      const numeric = isNumeric(columns[cell.column].type);
      matches.sort((a, b) => {
        const x = value(a),
          y = value(b);
        const order =
          x === y
            ? 0
            : x === null
              ? -1
              : y === null
                ? 1
                : numeric
                  ? Number(x) - Number(y) || compare(x, y)
                  : compare(x, y);
        return action === "asc" ? order : -order;
      });
    }
    const order = matches.map((r) => r.id);
    setView({ ids: order, changes: result.changes });
    setMessage(`${order.length} of ${all.length} loaded rows`);
    mark(order[0], cell.column, order);
    box.current!.scrollTop = 0;
  };
  const onKeyDown = (event: KeyboardEvent) => {
    if (event.target !== box.current && event.target instanceof HTMLButtonElement) return;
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
  const selected = viewer ? rowAt(tab, run, index, cell.row)?.[cell.column] : undefined;
  const cut = fullLength(tab, index, cell.row, cell.column);
  return (
    <>
      {tools && (
        <div class="grid-tools">
          <input
            id="result-find"
            type="search"
            aria-label="Find in loaded rows"
            placeholder="Find in loaded rows"
            value={filter}
            onInput={(e) => setFilter(e.currentTarget.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") apply("find");
            }}
          />
          <Btn onClick={() => apply("find")}>Next</Btn>
          <Btn onClick={() => apply("filter")}>Filter</Btn>
          <Btn onClick={() => apply("asc")}>Sort ↑</Btn>
          <Btn onClick={() => apply("desc")}>Sort ↓</Btn>
          <Btn onClick={() => apply("reset")}>Reset</Btn>
          <span role="status">
            {view && !ids
              ? "Rows changed. View reset."
              : message || "Loaded rows only · sort by marked column"}
          </span>
        </div>
      )}
      {viewer && (
        <div class="value-view">
          {cut !== undefined && <strong>Server value truncated · full length {cut}</strong>}
          <pre>
            {selected === null ? (
              "NULL"
            ) : selected === undefined ? (
              "Loading…"
            ) : selected === "" ? (
              "Empty text"
            ) : (
              <T text={selected} ml />
            )}
          </pre>
        </div>
      )}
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
              <th>
                <button
                  type="button"
                  title="Find, filter or sort loaded rows"
                  aria-label="Find, filter or sort loaded rows"
                  aria-pressed={tools || !!ids}
                  onClick={() => setTools(!tools)}
                >
                  <Icon name={ids ? "filter" : "search"} />
                </button>
                <button
                  type="button"
                  title="View marked value"
                  aria-label="View marked value"
                  aria-pressed={viewer}
                  onClick={() => setViewer(!viewer)}
                >
                  <Icon name="details" />
                </button>
              </th>
              {columns.map((column, i) => (
                <th
                  key={i}
                  scope="col"
                  class={isNumeric(column.type) ? "right" : ""}
                  title={vis(`${column.name || NO_NAME} ${column.type}`)}
                >
                  {column.name ? <T text={column.name} /> : <i>{NO_NAME}</i>}{" "}
                  <small>{vis(column.type)}</small>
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
                  <th scope="row">{row + 1}</th>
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
          finishEditing(tab);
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

// ---- widths ---------------------------------------------------------------------------

const NUMBER_WIDTH = 74;
const CHARACTER = 7.4;
const PADDING = 25;

function useWidths(tab: QueryTab, run: QueryRun, index: number, columns: QueryColumn[]): number[] {
  const measured = useRef<{ rows: number; widths: number[] }>({ rows: -1, widths: [] });
  const rows = Math.min(ROWS_MEASURED, run.results![index].rows);
  const held = Array.from({ length: rows }, (_, row) => rowAt(tab, run, index, row)).filter((row) => !!row);
  if (held.length > measured.current.rows) {
    const widths = columns.map(({ name, type }, i) => {
      const title = (name || NO_NAME).length + type.length + 2;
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
            <Btn onClick={() => runForMoreRows(tab)}>
              {`Run again for ${nextLimit(tab).toLocaleString("en")}`}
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
