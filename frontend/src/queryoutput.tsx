// What came back from a query: its results, one at a time, and the messages of
// the server. A notice about the query stands above them until it is dismissed.
import { useState } from "preact/hooks";
import type { ComponentChildren } from "preact";
import { Icon } from "./icons";
import { dismissNotice, newQuery, ranPart } from "./queryActions";
import { ResultGrid } from "./resultgrid";
import { moveInRow } from "./rowkeys";
import { isEditedSinceRun, selectInText, textOf } from "./sqleditor";
import { changed, dbView, type QueryTab } from "./store";
import { hhmmss, vis } from "./text";
import type { QueryNotice, QueryRun, RunMessage } from "./types";
import { copyCell } from "./querymenu";
import { exportItems } from "./resultexport";
import { openMenuUnder } from "./menu";
import { Btn, T, IconButton } from "./ui";
import { Later, Since } from "./waitview";
import { counted, shownKeys } from "./words";

interface OutputProps {
  tab: QueryTab;
  expanded: boolean;
  expand: (expanded: boolean) => void;
}

export function QueryOutput(props: OutputProps) {
  const { tab } = props;
  const { run, notice, right } = tab.held ?? {};
  return (
    <div class="query-output">
      {notice && <Notice tab={tab} notice={notice} />}
      {run ? (
        <Run key={`${tab.id}-${run.number}`} {...props} run={run} />
      ) : (
        (!right || right.allow) && (
          <p class="query-hint">
            Results appear here. <kbd>{shownKeys("Ctrl+Enter")}</kbd> runs the text, or only what is selected.
          </p>
        )
      )}
    </div>
  );
}

function Notice(props: { tab: QueryTab; notice: QueryNotice }) {
  const { tab, notice } = props;
  return (
    <div class={`band band-${notice.bad ? "bad" : "warn"}`} role="alert">
      <Icon name="warn" />
      <div class="band-text">
        <b>
          <T text={notice.title} />.
        </b>{" "}
        <T text={notice.text} />
      </div>
      <span class="grow" />
      {notice.look && (
        <Btn onClick={() => newQuery({ profile: tab.profile, db: tab.db }, notice.look)}>
          Query the changed rows
        </Btn>
      )}
      <Btn onClick={() => void dismissNotice(tab)}>Dismiss</Btn>
    </div>
  );
}

function Run(props: OutputProps & { run: QueryRun }) {
  const { tab, run } = props;
  const [tools, showTools] = useState(false);
  function setTools(open: boolean) {
    if (open && window.innerHeight < 540) props.expand(true);
    showTools(open);
  }
  const [viewer, setViewer] = useState(false);
  const results = run.results ?? [];
  const messages = run.messages ?? [];
  const isRunning = run.state === "running";
  if (isRunning && !results.length && !messages.length) return <Waiting run={run} />;

  const shown = tab.shown !== "messages" && results[tab.shown] ? tab.shown : firstShown(tab, run);
  return (
    <>
      <div class="result-tabs">
        <ResultTabs tab={tab} run={run} shown={shown} />
        <span class="grow" />
        {shown !== "messages" && !!results[shown]?.rows && (
          <div class="result-actions">
            <button
              type="button"
              aria-label="Find or filter rows"
              title="Find or filter rows"
              aria-pressed={tools}
              onClick={() => {
                setTools(!tools);
                requestAnimationFrame(() =>
                  document.getElementById(tools ? "result-grid" : "result-find")?.focus(),
                );
              }}
            >
              <Icon name="search" />
              <span>Find</span>
            </button>
            <button
              type="button"
              aria-label="View marked value"
              title="Inspect this row and its values"
              aria-pressed={viewer}
              onClick={() => {
                if (!viewer && window.innerHeight < 540) props.expand(true);
                setViewer(!viewer);
              }}
            >
              <Icon name="details" />
              <span>Inspect</span>
            </button>
          </div>
        )}
        {shown !== "messages" && !isRunning && !run.editing && (
          <>
            <IconButton
              icon="copy"
              label="Copy selected value"
              disabled={!results[shown]?.rows}
              onClick={() => copyCell(tab, run, shown)}
            />
            <IconButton
              icon="export"
              label="Export results"
              disabled={!results[shown]?.rows}
              onClick={(e) => openMenuUnder(e.currentTarget, { groups: [exportItems(tab, run, shown)] })}
            />
          </>
        )}
        <IconButton
          icon={props.expanded ? "restoreGrid" : "expandGrid"}
          label={props.expanded ? "Restore SQL editor" : "Expand results"}
          onClick={() => props.expand(!props.expanded)}
        />
        {run.editing && <Editing words={run.editing} />}
        {isRunning ? <Waiting run={run} /> : <HowItEnded run={run} />}
      </div>
      {isEditedSinceRun(tab) && <EarlierSQL tab={tab} />}
      {shown === "messages" ? (
        <Messages tab={tab} messages={messages} />
      ) : (
        <ResultGrid
          tools={tools}
          setTools={setTools}
          viewer={viewer}
          closeViewer={() => setViewer(false)}
          key={`${run.number} ${shown}`}
          tab={tab}
          run={run}
          index={shown}
        />
      )}
    </>
  );
}

/** Says that the results below are not of the text above, and leads to the SQL that they are of. */
function EarlierSQL(props: { tab: QueryTab }) {
  const { tab } = props;
  return (
    <div class="result-scope" role="status">
      <Icon name="info" />
      <span>These results are from the SQL before your edit.</span>
      <button
        type="button"
        class="link"
        title={vis(ranPart(tab))}
        onClick={() => newQuery({ profile: tab.profile, db: tab.db }, ranPart(tab))}
      >
        Open that SQL
      </button>
    </div>
  );
}

/** The first result, unless there is none or an error says why. */
function firstShown(tab: QueryTab, { results }: QueryRun): QueryTab["shown"] {
  return tab.shown === "messages" || !results?.length ? "messages" : 0;
}

function Waiting(props: { run: QueryRun }) {
  const { waiting, stopping, began } = props.run;
  return (
    <p class="query-hint" role="status">
      <Later>
        <span class="wait">
          <Icon name="waiting" cls="turning" />
          <T text={stopping ? "Asked the server to stop. Waiting for its answer" : waiting} />
          <Since since={Date.parse(began)} />
        </span>
      </Later>
    </p>
  );
}

function ResultTabs(props: { tab: QueryTab; run: QueryRun; shown: QueryTab["shown"] }) {
  const { tab, run, shown } = props;
  const results = run.results ?? [];
  const messages = run.messages ?? [];
  const errors = messages.filter((message) => message.error).length;
  const choices: Array<{ id: QueryTab["shown"]; content: ComponentChildren }> = results.map((result, i) => ({
    id: i,
    content: (
      <>
        {results.length > 1 ? `Result ${i + 1}` : "Result"}{" "}
        <span>{counted(result.rows, "row").replace(" ", result.more ? "+ " : " ")}</span>
        <Elsewhere tab={tab} database={result.database} isUnsure={result.mayBeElsewhere} />
      </>
    ),
  }));
  choices.push({
    id: "messages",
    content: (
      <>
        Messages{" "}
        {errors ? <b class="t-bad">{counted(errors, "error")}</b> : <span>{messages.length || ""}</span>}
      </>
    ),
  });
  const show = (id: QueryTab["shown"]) => {
    tab.shown = id;
    tab.cell = { row: 0, column: 0 };
    changed();
  };
  return (
    <div
      class="result-choices"
      role="tablist"
      aria-label="Results"
      onKeyDown={(event) => {
        const at = choices.findIndex(({ id }) => id === shown);
        const to = moveInRow(event.key, at, choices.length);
        if (to === undefined) return;
        (event.currentTarget.children[to] as HTMLElement).focus();
        show(choices[to].id);
        event.preventDefault();
      }}
    >
      {choices.map(({ id, content }) => (
        <button
          key={id}
          type="button"
          role="tab"
          aria-selected={id === shown}
          tabIndex={id === shown ? 0 : -1}
          onClick={() => show(id)}
        >
          {content}
        </button>
      ))}
    </div>
  );
}

/** Names the database of a result that did not come from the one the query stands in now. */
function Elsewhere(props: { tab: QueryTab; database: string; isUnsure: boolean }) {
  const { tab, database, isUnsure } = props;
  const here = dbView(tab.profile, tab.db)?.name ?? tab.held?.databaseName;
  if (database !== here)
    return (
      <span class="elsewhere">
        in <T text={database} />
      </span>
    );
  if (!isUnsure) return null;
  return (
    <span title="The text ran code that it does not show, such as a procedure. That can have read from another database.">
      may be from elsewhere
    </span>
  );
}

/** A change of a row is under way; the query waits for it. */
function Editing(props: { words: string }) {
  return (
    <span class="wait" role="status">
      <Icon name="waiting" cls="turning" />
      <T text={props.words} />
    </span>
  );
}

/** How a run ended. A cancel has three ends, and "not known" is never rounded to one of the others. */
function HowItEnded(props: { run: QueryRun }) {
  const { number, state, began, ended, results } = props.run;
  const took = ended ? duration(Date.parse(ended) - Date.parse(began)) : "";
  const words: Record<Exclude<QueryRun["state"], "running">, ComponentChildren> = {
    done: `${hhmmss(ended)}, ${took}`,
    failed: `stopped by an error at ${hhmmss(ended)}, after ${took}`,
    cancelled: (
      <>
        <b class="t-warn">Cancelled</b>, confirmed by the server after {took}
      </>
    ),
    "finished-first": (
      <>
        <b>Finished before the cancel arrived.</b>{" "}
        {results?.some((result) => result.more) ? "These are its first rows" : "This result is complete"}
      </>
    ),
    unknown: <b class="t-bad">Not known whether it stopped</b>,
  };
  return (
    <span class="run-end" role="status" data-run={number}>
      {state !== "running" && words[state]}
    </span>
  );
}

const duration = (ms: number) => `${(ms / 1000).toFixed(ms < 10_000 ? 3 : 1)} s`;

function Messages(props: { tab: QueryTab; messages: RunMessage[] }) {
  const { tab, messages } = props;
  if (!messages.length) return <p class="query-hint">The server sent no messages.</p>;
  return (
    <ul class="run-messages" tabIndex={0}>
      {messages.map((message, i) => (
        <li key={i} class={message.error ? "is-error" : ""}>
          {message.error && <Icon name="warn" />}
          <Line tab={tab} message={message} />
          {message.code ? (
            <pre class="run-code">
              <T text={message.text} ml />
            </pre>
          ) : message.outdated ? (
            <s>
              <T text={message.text} ml />
            </s>
          ) : (
            <T text={message.text} ml />
          )}
          {message.refused && <span class="quiet"> Nothing was sent to the server.</span>}
        </li>
      ))}
    </ul>
  );
}

/** Leads to the place in the text, for as long as the text is the one that was run. */
function Line(props: { tab: QueryTab; message: RunMessage }) {
  const { tab, message } = props;
  const { line, from, to } = message;
  if (!line) return null;
  if (tab.ran?.text !== textOf(tab) || to <= from) return <b>Line {line} </b>;
  return (
    <>
      <button type="button" class="link" onClick={() => selectInText(tab, from, to)}>
        Line {line}
      </button>{" "}
    </>
  );
}
