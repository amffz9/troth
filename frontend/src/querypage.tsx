// The page of a query: the text above, the results below, and between them the
// bar that runs it (querybar.tsx).
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { Band, OutdatedBand } from "./bands";
import { expandStar } from "./expandstar";
import { nameOfKey } from "./keys";
import { openMenuFor } from "./menu";
import { placeName } from "./places";
import { chooseOtherPlace, endTransaction, knownToProgram, runQuery, runStatement } from "./queryActions";
import { QueryBar } from "./querybar";
import { queryMenu } from "./querymenu";
import { QueryOutput } from "./queryoutput";
import { followParameters, QueryParameters } from "./queryparams";
import { EDITOR_ID, labelEditor, markErrors, mountEditor, textOf } from "./sqleditor";
import { changed, dbView, type QueryTab, tabPlace } from "./store";
import { vis } from "./text";
import { T } from "./ui";
import { accessWord } from "./words";

const shortcuts: Record<string, (tab: QueryTab) => void> = {
  "Alt+Enter": (tab) => void expandStar(tab),
  "Ctrl+Alt+Enter": (tab) => void runStatement(tab),
  "Ctrl+Enter": (tab) => void runQuery(tab),
  "Ctrl+Shift+Enter": (tab) => void endTransaction(tab, true),
  "Ctrl+Shift+Backspace": (tab) => void endTransaction(tab, false),
};

export function QueryPage(props: { tab: QueryTab }) {
  const { tab } = props;
  const [expanded, setExpanded] = useState(false);
  const resultsOnly = expanded && !!tab.held?.run;
  useEffect(() => {
    void knownToProgram(tab);
    followParameters(tab, 0);
  }, [tab]);
  return (
    <div
      class="query-page"
      onKeyDownCapture={(event) => {
        const run = shortcuts[nameOfKey(event)];
        if (!run) return;
        if (!event.repeat) run(tab);
        event.preventDefault();
        event.stopPropagation();
      }}
      onKeyDown={(event) => event.stopPropagation()} // the keys of rows on a page mean nothing here
    >
      <OutdatedBand view={tab.id} />
      {tab.error !== undefined && <NotKnown tab={tab} />}
      <div
        class="query-top"
        onFocusIn={() => setExpanded(false)}
        style={{
          height: resultsOnly ? "0px" : `${tab.split}%`,
          overflow: resultsOnly ? "hidden" : undefined,
        }}
      >
        <SqlEditor key={tab.id} tab={tab} />
        <QueryParameters tab={tab} />
      </div>
      {!resultsOnly && <Split tab={tab} />}
      <QueryBar tab={tab} />
      <QueryOutput tab={tab} expanded={resultsOnly} expand={setExpanded} />
    </div>
  );
}

/** The program cannot run it where it is. The text stays, and can go elsewhere. */
function NotKnown(props: { tab: QueryTab }) {
  const { tab } = props;
  return (
    <Band tone="warn" step={{ label: "Choose a database…", run: () => chooseOtherPlace(tab) }}>
      <b>This query cannot run in {<T text={tab.placeWords} />}.</b> <T text={tab.error} />{" "}
      <button type="button" class="link" onClick={() => void knownToProgram(tab)}>
        Try again
      </button>
    </Band>
  );
}

function SqlEditor(props: { tab: QueryTab }) {
  const { tab } = props;
  const host = useRef<HTMLDivElement>(null);
  const database = dbView(tab.profile, tab.db);
  const where = [placeName(tabPlace(tab)!), database && accessWord(database.readOnly)];
  const label = vis(`SQL for ${where.filter(Boolean).join(", ")}`);
  useLayoutEffect(() => mountEditor(tab, host.current!), [tab]);
  useEffect(() => labelEditor(tab, label), [tab, label]);

  const run = tab.held?.run;
  useEffect(() => {
    const errors = (run?.messages ?? []).filter((message) => message.error && message.to > message.from);
    if (tab.ran?.text === textOf(tab)) markErrors(tab, errors);
  }, [tab, run?.number, run?.state]);

  return (
    <div
      id={EDITOR_ID}
      ref={host}
      class="sql-editor"
      data-field
      onContextMenu={(event) => openMenuFor(event, queryMenu(tab, true))}
    />
  );
}

const LEAST = 15;
const MOST = 85;
const STEP = 5;

/** The border between the text and the bar. Drag it, or focus it and use the arrow keys. */
function Split(props: { tab: QueryTab }) {
  const { tab } = props;
  const setSplit = (percent: number) => {
    tab.split = Math.round(Math.min(MOST, Math.max(LEAST, percent)));
    changed();
  };
  const onPointerDown = (event: PointerEvent & { currentTarget: HTMLElement }) => {
    const border = event.currentTarget;
    const page = border.parentElement!.getBoundingClientRect();
    const start = tab.split;
    const onMove = (move: PointerEvent) =>
      setSplit(start + ((move.clientY - event.clientY) / page.height) * 100);
    border.setPointerCapture(event.pointerId);
    border.addEventListener("pointermove", onMove);
    border.addEventListener("lostpointercapture", () => border.removeEventListener("pointermove", onMove), {
      once: true,
    });
    event.preventDefault();
  };
  return (
    <div
      class="query-split"
      role="separator"
      aria-orientation="horizontal"
      aria-label="Height of the text"
      aria-valuenow={tab.split}
      aria-valuemin={LEAST}
      aria-valuemax={MOST}
      tabIndex={0}
      onPointerDown={onPointerDown}
      onKeyDown={(event) => {
        const to: Record<string, number> = {
          ArrowUp: tab.split - STEP,
          ArrowDown: tab.split + STEP,
          Home: LEAST,
          End: MOST,
        };
        if (to[event.key] === undefined) return;
        setSplit(to[event.key]);
        event.preventDefault();
      }}
    />
  );
}
