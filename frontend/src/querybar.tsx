// The bar between the text of a query and its results: Run or Stop, whether and
// how it may run here, what happens to changes, and the open transaction.
import { Icon } from "./icons";
import { openMenuUnder } from "./menu";
import { databaseStep } from "./nextstep";
import { endTransaction, runQuery, setTransactionMode, stopQuery } from "./queryActions";
import { selectionOf } from "./sqleditor";
import { conn, dbView, type QueryTab, state } from "./store";
import type { QueryRight, TransactionMode, TransactionView } from "./types";
import { Btn, T } from "./ui";
import { Elapsed, Later } from "./waitview";
import { counted, shownKeys } from "./words";

/** The ways to treat changes, as they are offered. */
export const modes: Record<TransactionMode, { label: string; why: string }> = {
  ask: {
    label: "Ask before keeping changes",
    why: "Auto-commit is off for data changes. Troth opens a transaction. SQL that commits explicitly and some MySQL or MariaDB statements can commit immediately.",
  },
  each: {
    label: "Keep each change at once",
    why: "Auto-commit is on. Every statement is kept as soon as it has run. It cannot be rolled back.",
  },
  manual: {
    label: "Manual",
    why: "Troth starts a transaction even for reads. Some MySQL or MariaDB statements commit immediately.",
  },
};

export function QueryBar(props: { tab: QueryTab }) {
  const { tab } = props;
  const { right, transaction } = tab.held ?? {};
  return (
    <div class="query-bar" role="toolbar" aria-label="Run and transaction">
      <RunButton tab={tab} />
      <span class="query-target">
        <Icon name="database" />
        <T tip text={tab.held?.databaseName || dbView(tab.profile, tab.db)?.name} />
      </span>
      {right && <Right tab={tab} right={right} />}
      {/* Where only statements that read are sent, there is nothing to keep. */}
      {right?.allow && transaction && (!right.readOnly || transaction.open) && (
        <ModeButton tab={tab} transaction={transaction} />
      )}
      {transaction?.open && <Transaction tab={tab} transaction={transaction} />}
    </div>
  );
}

function RunButton(props: { tab: QueryTab }) {
  const { tab } = props;
  const { run, right, transaction } = tab.held ?? {};
  if (run?.state === "running")
    return (
      <button
        type="button"
        id="query-run"
        class="btn"
        disabled={run.stopping}
        onClick={() => void stopQuery(tab)}
      >
        <Icon name="stop" /> {run.stopping ? "Stopping…" : "Stop"} <Elapsed since={Date.parse(run.began)} />
      </button>
    );
  const { from, to } = selectionOf(tab);
  const isOff = state.contactLost !== undefined || (!!right && !right.allow) || !!transaction?.ending;
  return (
    <button
      type="button"
      id="query-run"
      class="btn primary"
      title={`${shownKeys("Ctrl+Enter")}. Runs what is selected, or else everything`}
      disabled={isOff}
      onClick={(event) => {
        if (event.detail < 2) void runQuery(tab);
      }}
    >
      <Icon name="play" /> {from < to ? "Run: selection" : "Run"}
    </button>
  );
}

/** What stands in the way of running it here, or what is special about it. */
function Right(props: { tab: QueryTab; right: QueryRight }) {
  const { tab, right } = props;
  if (right.allow)
    return (
      <span class="query-right" title={[right.words, ...(right.rights ?? [])].join(" · ")}>
        <Icon name={right.readOnly ? "lock" : "edit"} />{" "}
        {right.warn ? (
          <>
            Read-only in Troth{" "}
            <span class="query-warning t-warn">
              <Icon name="warn" />
              {right.rights?.length ? "Login can write" : "Login permissions unknown"}
            </span>
          </>
        ) : (
          <T text={right.words || (right.readOnly ? "Read-only" : "Writable")} />
        )}
      </span>
    );
  const connection = conn(tab.profile);
  const database = dbView(tab.profile, tab.db);
  const step = connection && database ? databaseStep(connection, database) : undefined;
  return (
    <>
      <span class="query-right t-warn" role="status">
        <Icon name="warn" /> <T text={right.reason} />
      </span>
      {step && <Btn onClick={step.run}>{step.label}</Btn>}
    </>
  );
}

function ModeButton(props: { tab: QueryTab; transaction: TransactionView }) {
  const { tab, transaction } = props;
  const { mode, open } = transaction;
  const choose = (button: Element) =>
    openMenuUnder(button, {
      head: { title: "When a statement changes data" },
      groups: [
        (Object.keys(modes) as TransactionMode[]).map((value) => ({
          label: modes[value].label,
          note:
            value === "each"
              ? "Auto-commit on"
              : value === "ask"
                ? "Auto-commit off for changes"
                : "Explicit transaction",
          choice: "radio" as const,
          on: value === mode,
          run: () => void setTransactionMode(tab, value),
        })),
      ],
    });
  return (
    <button
      type="button"
      id="query-mode"
      class={"btn" + (mode === "each" ? " t-warn" : "")}
      aria-haspopup="menu"
      disabled={open}
      title={open ? "Commit or roll back first" : modes[mode].why}
      onClick={(event) => choose(event.currentTarget)}
    >
      {modes[mode].label} <Icon name="down" />
    </button>
  );
}

function Transaction(props: { tab: QueryTab; transaction: TransactionView }) {
  const { tab, transaction } = props;
  const { since, rows, ending, onlyRollback } = transaction;
  const isRunning = tab.held?.run?.state === "running";
  const isOff = isRunning || state.contactLost !== undefined;
  return (
    <span class="query-transaction">
      <Icon name="warn" />
      <span>
        Open for <b>{since && <Elapsed since={Date.parse(since)} />}</b>
        {rows ? `, ${counted(rows, "row")} changed` : ", nothing changed yet"}
        {onlyRollback && ". After the error it can only be rolled back"}
      </span>
      {ending ? (
        <Ending tab={tab} ending={ending} />
      ) : (
        <>
          <Btn
            id="query-commit"
            title={shownKeys("Ctrl+Shift+Enter")}
            disabled={isOff || onlyRollback}
            onClick={() => void endTransaction(tab, true)}
          >
            <Icon name="tick" /> Commit
          </Btn>
          <Btn
            id="query-rollback"
            title={shownKeys("Ctrl+Shift+Backspace")}
            disabled={isOff}
            onClick={() => void endTransaction(tab, false)}
          >
            <Icon name="rollback" /> Rollback
          </Btn>
        </>
      )}
    </span>
  );
}

/** The server was asked to end it. */
function Ending(props: { tab: QueryTab; ending: "commit" | "rollback" }) {
  return (
    <Later>
      <span role="status">{props.ending === "commit" ? "Committing…" : "Rolling back…"}</span>
      <Btn onClick={() => void stopQuery(props.tab)}>Stop waiting</Btn>
    </Later>
  );
}
